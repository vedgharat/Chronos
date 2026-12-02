# Contributing

Run `make bootstrap` with the Go and Node versions listed in the README. Add a regression test when changing evidence interpretation, authorization, serialization or publication ordering. Synthetic inputs should use fictitious principals, accounts and reserved documentation IP addresses. Keep original captured bytes and normalized records distinct.

Run `make lint test test-race`. For PostgreSQL and browser changes run `make test-integration` and `make test-e2e` against the local demo. Changes to SQL under `db/queries` must regenerate typed bindings with `.cache/binaries/sqlc generate`. Changes to production dependencies must update the lockfiles and third-party notices with `scripts/license-notices.py`.

Document new resource, parser and rule semantics with the source evidence that supports them. A change to a rule's interpretation needs a new rule version. A change to the signed bundle format needs a schema version and offline test vectors.

The native and Compose workflows are local. Pull requests should use public runner capabilities and synthetic fixtures. [Security reporting guidance](SECURITY.md).
