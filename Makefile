.PHONY: verify build-matrix resource-baseline rollback-stand

verify:
	@/usr/local/bin/mcpshka verify-production

build-matrix:
	@python3 packaging/lab/build_matrix.py

resource-baseline:
	@python3 packaging/lab/resource_baseline.py

rollback-stand:
	@python3 packaging/lab/rollback_stand.py
