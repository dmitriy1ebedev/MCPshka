#!/usr/bin/env python3
"""Offline SQLite migration harness. Never operates on active production state.

This prepares P3; it does not replace the production JSON stores. Input must be
a quiescent copy. Payloads may contain secrets: only counts/hashes are printed.
"""
import argparse
import hashlib
import os
import pathlib
import shutil
import sqlite3
import stat
import sys
import tempfile
import time

MAX_BYTES = 64 * 1024 * 1024
MAX_FILES = 10000
LIVE = pathlib.Path('/var/lib/mcpshka')


def offline(path):
    path = pathlib.Path(path).absolute()
    if LIVE == path.resolve() or LIVE in path.resolve().parents:
        raise ValueError('an offline copy is required')
    for part in (path, *path.parents):
        if part.is_symlink():
            raise ValueError('symlink path rejected')
    return path


def digest(payload):
    return hashlib.sha256(payload).hexdigest()


def reject_walk_error(error):
    raise error


def read_records(source, limit):
    records = []
    total = 0
    directories = 0
    deadline = time.monotonic() + 30
    for root, dirs, files in os.walk(source, followlinks=False, onerror=reject_walk_error):
        directories += 1
        if directories > MAX_FILES:
            raise ValueError('directory budget exceeded')
        # Job HOME contains reproducible tool caches, not durable job state.
        if pathlib.Path(root) == source / 'jobs' and '.home' in dirs:
            dirs.remove('.home')
        for name in dirs:
            if (pathlib.Path(root) / name).is_symlink():
                raise ValueError('symlink directory rejected')
        for name in sorted(files):
            if time.monotonic() > deadline:
                raise ValueError('snapshot deadline exceeded')
            path = pathlib.Path(root) / name
            fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
            try:
                before = os.fstat(fd)
                if not stat.S_ISREG(before.st_mode):
                    raise ValueError('non-regular state file rejected')
                if total + before.st_size > limit or len(records) >= MAX_FILES:
                    raise ValueError('snapshot budget exceeded')
                with os.fdopen(fd, 'rb', closefd=False) as stream:
                    payload = stream.read(limit - total + 1)
                after = os.fstat(fd)
                if len(payload) != before.st_size or (before.st_mtime_ns, before.st_ctime_ns) != (after.st_mtime_ns, after.st_ctime_ns):
                    raise ValueError('source changed during snapshot')
            finally:
                os.close(fd)
            total += len(payload)
            if total > limit:
                raise ValueError('snapshot budget exceeded')
            records.append((path.relative_to(source).as_posix(), payload, digest(payload)))
    return records, total


def connect(database, readonly=False):
    if readonly:
        connection = sqlite3.connect(database.as_uri() + '?mode=ro', uri=True, timeout=5)
    else:
        connection = sqlite3.connect(database, timeout=5)
    connection.execute('PRAGMA trusted_schema=OFF')
    deadline = time.monotonic() + 15
    connection.set_progress_handler(lambda: time.monotonic() > deadline, 10000)
    connection.setlimit(sqlite3.SQLITE_LIMIT_LENGTH, MAX_BYTES + 1024)
    return connection


def snapshot(source, database, limit):
    source, database = offline(source), offline(database)
    if not source.is_dir() or database.exists():
        raise ValueError('source must exist and database must be new')
    records, total = read_records(source, limit)
    fd, temporary = tempfile.mkstemp(prefix='.state-', dir=database.parent)
    os.close(fd)
    temporary = pathlib.Path(temporary)
    try:
        with connect(temporary) as connection:
            connection.execute('PRAGMA journal_mode=WAL')
            connection.execute('CREATE TABLE records (path TEXT PRIMARY KEY, payload BLOB NOT NULL, sha256 TEXT NOT NULL)')
            connection.executemany('INSERT INTO records VALUES (?,?,?)', records)
            connection.execute('PRAGMA user_version=1')
        connection.execute('PRAGMA wal_checkpoint(TRUNCATE)')
        connection.close()
        os.link(temporary, database)  # Atomic publication; never overwrite.
        print(f'snapshot: files={len(records)} bytes={total} schema=1')
    finally:
        temporary.unlink(missing_ok=True)
        for suffix in ('-wal', '-shm'):
            pathlib.Path(str(temporary) + suffix).unlink(missing_ok=True)


def migrate(database, version):
    database = offline(database)
    if not database.is_file() or version not in (1, 2):
        raise ValueError('existing database and schema 1 or 2 required')
    with connect(database) as connection:
        current = connection.execute('PRAGMA user_version').fetchone()[0]
        if current not in (1, 2):
            raise ValueError('unknown schema; migration refused')
        connection.execute('BEGIN IMMEDIATE')
        if current == 1 and version == 2:
            connection.execute('ALTER TABLE records ADD COLUMN size_bytes INTEGER NOT NULL DEFAULT 0')
            connection.execute('UPDATE records SET size_bytes=length(payload)')
        elif current == 2 and version == 1:
            connection.execute('ALTER TABLE records DROP COLUMN size_bytes')
        connection.execute(f'PRAGMA user_version={version}')
    connection.close()
    print(f'migration: schema={version}')


def restore(database, destination, limit):
    database, destination = offline(database), offline(destination)
    if destination.exists():
        raise ValueError('restore destination must be new')
    with connect(database, readonly=True) as connection:
        if connection.execute('PRAGMA user_version').fetchone()[0] not in (1, 2):
            raise ValueError('unknown schema')
        rows = connection.execute('SELECT path,length(payload) FROM records LIMIT ?', (MAX_FILES + 1,)).fetchall()
        if len(rows) > MAX_FILES or any(not isinstance(row[1], int) for row in rows) or sum(row[1] for row in rows) > limit:
            raise ValueError('restore budget exceeded')
        for name, _ in rows:
            if not isinstance(name, str):
                raise ValueError('unsafe record path')
            path = pathlib.PurePosixPath(name)
            if path.is_absolute() or not path.parts or any(part in ('..', '.') for part in path.parts) or path.as_posix() != name:
                raise ValueError('unsafe record path')
        temporary = pathlib.Path(tempfile.mkdtemp(prefix='.restore-', dir=destination.parent))
        try:
            deadline = time.monotonic() + 30
            for name, payload, checksum in connection.execute('SELECT path,payload,sha256 FROM records ORDER BY path'):
                if time.monotonic() > deadline:
                    raise ValueError('restore deadline exceeded')
                if not isinstance(payload, bytes) or not isinstance(checksum, str) or digest(payload) != checksum:
                    raise ValueError('state checksum mismatch')
                path = temporary / name
                path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
                with os.fdopen(fd, 'wb') as stream:
                    stream.write(payload)
                    stream.flush()
                    os.fsync(stream.fileno())
            # Destination was absent; this harness requires exclusive ownership
            # of its offline staging directory, just like repository leases.
            if destination.exists():
                raise ValueError('restore destination appeared during operation')
            temporary.rename(destination)
            print(f'restored: files={len(rows)}')
        finally:
            if temporary.exists():
                shutil.rmtree(temporary)
    connection.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('snapshot', 'migrate', 'restore'))
    parser.add_argument('source')
    parser.add_argument('target')
    parser.add_argument('--max-bytes', type=int, default=MAX_BYTES)
    args = parser.parse_args()
    if not 0 < args.max_bytes <= MAX_BYTES:
        parser.error('max-bytes must be between 1 and 67108864')
    os.umask(0o077)
    try:
        if args.action == 'snapshot':
            snapshot(args.source, args.target, args.max_bytes)
        elif args.action == 'migrate':
            migrate(args.source, int(args.target))
        else:
            restore(args.source, args.target, args.max_bytes)
    except (ValueError, OSError, sqlite3.Error):
        # Never print paths, SQL errors or payloads from secret-bearing state.
        print('state operation rejected; source preserved', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
