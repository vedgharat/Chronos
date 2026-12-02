# Security

Chronos processes untrusted evidence and maintains sensitive records. Treat the local database, vault, signing key and host as trusted administrative boundaries. Use an independent verification key for bundles and keep default ports private. [Deployment and recovery](docs/security/deployment.md).

Report suspected vulnerabilities through the repository's private vulnerability reporting channel if enabled, or contact its maintainers through an existing private channel. Include the affected version, a description of the impact and relevant local diagnostic information. Use synthetic evidence in reports. Preserve production evidence and credentials in their existing trust boundary.

The current release series is 0.1.x. The [verification report](docs/VERIFICATION.md) records the exercised environment and outstanding checks.
