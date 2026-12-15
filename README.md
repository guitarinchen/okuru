# okuru

**English** | [日本語](README.ja.md)

A self-hostable file handoff service. Upload a file, pick an expiry, a download limit and an optional password, and share the link. The file deletes itself when it is no longer needed.

It is built to run **entirely on your laptop** against [Floci](https://github.com/floci-io/floci) (a local AWS emulator), and the **same Terraform** deploys it to real AWS.

> Status: the full feature set (Phases 1–3 plus e-mail notifications) works locally and is covered by tests. The AWS environment (`envs/aws`) validates but has not been applied to a real account yet; see [Status](#status).

## Features

- No accounts. Uploading gives you a share link and a private manage link.
- Expiry (1 hour – 7 days), maximum download count, optional password (argon2id).
- Password protection that does not leak: the file name and size are hidden until the password is correct, and 5 wrong attempts lock the file for 15 minutes.
- A manage page with status, download history (IP addresses are stored only as salted hashes) and instant deletion.
- E-mail notification to the sender on each download (SNS → Lambda → SES).
- Automatic cleanup of expired, exhausted and abandoned uploads.
- Files go browser ⇄ S3 directly through presigned URLs. Lambda never carries the bytes.

## Quick start (local, no AWS account)

Requirements: Docker (with Compose). Nothing else is installed on the host.

```sh
docker compose up --build
```

The first run builds the images, compiles the Lambdas and applies Terraform to Floci (a few minutes). When the log says `Ready`, open <http://localhost:5173>. State is kept in Docker volumes, so later runs are quick. To reset everything, run `docker compose down -v`.

For development you can run the tools on the host instead (needs Terraform ≥ 1.6, Go, `zip`, Node.js, and the AWS CLI): `scripts/up.sh` starts Floci and applies Terraform, and `scripts/dev.sh` serves the UI with Vite hot reload. Use one mode or the other, not both: they keep separate Terraform state.

Check the API end to end (about 2 minutes, mostly waiting for an expiry; needs `curl` and `jq`, and a stack started by either mode):

```sh
scripts/smoke.sh                  # SKIP_CLEANUP=1 skips the expiry wait
```

Firefox note: Floci's presigned URLs use `http://localhost.floci.io:4566`. Firefox's HTTPS-Only Mode blocks it, so add an exception for that host. The console warning about an insecure connection on download is expected locally and does not appear on AWS.

## Architecture

```mermaid
flowchart LR
    SPA["Web SPA (Svelte)"]
    subgraph AWS["AWS / Floci"]
      APIGW["API Gateway (HTTP API)"] --> API["Lambda: api (Go)"]
      API --> DDB[("DynamoDB<br/>files / events")]
      API -->|"presign / Head / Delete"| S3[("S3")]
      API -->|"publish"| SNS["SNS"] --> MAIL["Lambda: mailer"] --> SES["SES"]
      SCH["Scheduler (5 min)"] --> CLN["Lambda: cleanup"] --> DDB
      CLN --> S3
      S3 -->|"ObjectCreated"| SQS["SQS"] --> FIN["Lambda: finalize (SHA-256)"] --> DDB
    end
    SPA -->|"/api/*"| APIGW
    SPA -->|"PUT / GET (presigned)"| S3
```

On AWS, CloudFront serves the SPA from S3 and forwards `/api/*` to API Gateway, so everything lives on one domain.
Details: [docs/architecture.md](docs/architecture.md).

## Design decisions

The full list is in [CLAUDE.md](CLAUDE.md) (D1–D11). The ones worth discussing:

- **Download counts are spent atomically when the URL is issued.** A DynamoDB conditional `UpdateItem` checks status, expiry, limit and lock in one write. The test suite fires parallel requests at a limit of 5 (50 in the unit test, 20 against Floci) and requires exactly 5 successes. Counting at issue time is deliberate: the server cannot know whether a transfer later succeeded (D6).
- **Password check comes before the counter.** A wrong password never consumes a download; failures are counted atomically, so a parallel burst cannot exceed the 5-attempt limit.
- **The app decides expiry; TTL and S3 Lifecycle are only a backstop** (D7). DynamoDB TTL can lag by up to 48 hours.
- **Cleanup deletes the S3 object first, then marks the record deleted**, so a failure in between is retried and never leaves an orphan object. A sparse GSI means the sweep only reads files that can be due.
- **Manage tokens** are `{id}.{secret}`; only the SHA-256 of the secret is stored, compared in constant time.
- **No Lambda-in-the-data-path.** Presigned URLs keep file bytes off Lambda and API Gateway (no 10 MB / 6 MB payload limits).
- **The Terraform modules contain no environment branching** (D4). `envs/local` and `envs/aws` differ only in providers and environment-specific resources.

### What Floci taught

Floci is a good emulator but not AWS. Findings are recorded in [docs/floci-spike.md](docs/floci-spike.md), with the fallbacks. For example, Floci does not enforce a signed `Content-Length`, so `complete` verifies the object size with `HeadObject` instead of trusting the presigned URL (kept on AWS as defense in depth).

## Tests

```sh
make up                # start the local stack (Docker only)
make check             # lint + unit tests + build (no stack needed)
make test              # Go unit tests (domain, handler, workers)
make test-integration  # Go integration tests against Floci (after make up)
make smoke             # API end to end (after make up; SKIP_CLEANUP=1 skips the expiry wait)
make e2e-install       # first time only: install Chromium for Playwright
make e2e               # browser E2E (Playwright) against the local stack (after make up)
make help              # list all targets
```

These need Go, Node.js and Terraform on the host (the local stack itself needs only Docker). Each target is a thin wrapper, so you can also run the underlying `go test` / `npm run` commands directly.

CI ([.github/workflows/ci.yaml](.github/workflows/ci.yaml)) runs lint, unit tests, `terraform validate`/`tflint`, and starts Floci with Docker Compose to run the integration and smoke tests.

## Deploying to AWS

```sh
make aws-plan DOMAIN_NAME=files.example.com HOSTED_ZONE_ID=Z123...   # review the changes
make deploy   DOMAIN_NAME=files.example.com HOSTED_ZONE_ID=Z123...   # infrastructure + SPA
```

`make deploy` builds the Lambdas, runs `terraform apply` (it asks for confirmation) and then publishes the SPA (`scripts/deploy-web.sh`). Use `ARCH=arm64` for Graviton, and `make aws-destroy CONFIRM=yes` to remove everything. The values can also go in `infra/terraform/envs/aws/terraform.tfvars` (git-ignored).

This needs a Route 53 hosted zone. SES starts in its sandbox (verified recipients only) until you request production access. Steps and open questions: [docs/architecture.md](docs/architecture.md#aws-へのデプロイ手順).

## Status

| Area | State |
|---|---|
| Upload, download, password, lockout, manage, delete | Done, tested locally |
| Cleanup, SHA-256 finalize, e-mail notification | Done, tested locally |
| CI (GitHub Actions) | Written, not yet run on GitHub |
| `envs/aws` (CloudFront, ACM, SES domain) | Written and validated, **not applied to a real AWS account** |
| UI (progress, drag and drop, responsive, Japanese/English), browser E2E tests | Done, tested locally |
| E2E encryption, CLI, multipart upload | Later (Phase 5) |

Roadmap: [docs/roadmap.md](docs/roadmap.md).

## Documentation

Docs are written in Japanese (D10).

- [Requirements](docs/requirements.md) · [Architecture](docs/architecture.md) · [Data model](docs/data-model.md) · [API](docs/api.md) · [Floci spike results](docs/floci-spike.md) · [Roadmap](docs/roadmap.md)

## License

[MIT](LICENSE)
