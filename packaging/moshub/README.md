# MosHub CI snapshots

MosHub is the third CI provider, alongside GitHub and GitVerse. The private
project is `lda6994/mcpshka` (87912), accessed only through verified HTTPS.
SSH is not used: its host identity has not been established.

`python3 -B packaging/moshub/snapshot.py plan` reports the clean committed
HEAD and tree without reading credentials or accessing the network.
`publish` publishes a deterministic parentless commit with that exact tree to
`mcpshka-snapshots/<source SHA>`. Any clean source branch is accepted.
Existing refs must match exactly; remote `main` is never modified.
The source SHA and tree are recorded in the snapshot commit message.

Run publication as the owner of `/var/lib/mcpshka/moshub/api_token` (mode 0600).
The API uses a PRIVATE-TOKEN header without redirects. Git uses an ephemeral
askpass script in a 0700 directory; the script reads the token from its file.
Tokens are never placed in URLs, arguments, logs or Git configuration.
An authenticated API ref readback verifies publication. After an interrupted
push, retrying the same source reconciles the immutable ref without replacing it.

Offline checks:
`python3 -B -m unittest discover -s packaging/moshub -p 'test_*.py'`.
CI evidence does not authorize deployment.
