# ConfigVault — Configuration Management System

A hierarchical configuration management system with encryption, versioning,
audit logging, multi-region replication, and real-time config push.

## Features

1. **Hierarchical Config Store** — global → environment → service → instance
2. **Secret Encryption** — AES-256-GCM at rest and in transit
3. **Config Versioning** — rollback and diff viewer
4. **Real-time Push** — WebSocket + long-polling
5. **Terraform Provider** — infrastructure-as-code integration
6. **Kubernetes Operator** — auto-inject configs into pods
7. **Audit Log** — who, what, when for all changes
8. **CLI + Web UI** — manage configs from terminal or browser
9. **Multi-region Replication** — CRDT-based conflict resolution

## Quick Start

```bash
# Build
go build -o configvault .

# Run with demo data
./configvault -seed

# Or with a persistent encryption key
./configvault -encrypt-key $(openssl rand -hex 32) -seed
```

## API

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/configs` | Create config |
| GET | `/api/v1/configs` | List configs |
| GET | `/api/v1/configs/{path}` | Get config |
| PUT | `/api/v1/configs/{path}` | Update config |
| DELETE | `/api/v1/configs/{path}` | Delete config |
| GET | `/api/v1/configs/{path}/versions` | Version history |
| POST | `/api/v1/configs/{path}/rollback` | Rollback |
| GET | `/api/v1/configs/{path}/diff` | Diff versions |
| WS | `/ws` | Real-time updates |
| GET | `/api/v1/poll` | Long-polling |
| GET | `/api/v1/audit` | Audit log |
| GET | `/api/v1/replication/events` | Replication events |
| POST | `/api/v1/replication/push` | Push remote event |
| GET | `/api/v1/replication/regions` | List regions |
| GET | `/health` | Health check |
| GET | `/ready` | Readiness check |

## CLI Usage

```bash
# Get a config
cv get global:db_host

# Get decrypted secret
cv get global:api_key --decrypt

# Create a config
cv set global:db_host localhost:5432

# Create a secret
cv set global:api_key sk-secret-123 --secret

# Update
cv update global:db_host prod-db:5432

# List
cv list global:

# Version history
cv versions global:db_host

# Rollback
cv rollback global:db_host 1

# Diff
cv diff global:db_host 1 2

# Audit log
cv audit

# Interactive mode
cv
```

## Architecture

```
┌─────────────┐     ┌──────────────┐     ┌─────────────┐
│   CLI       │     │   Web UI     │     │  Terraform  │
│  (cmd/)     │     │  (web/)      │     │  Provider   │
└──────┬──────┘     └──────┬───────┘     └──────┬──────┘
       │                   │                     │
       └───────────────────┼─────────────────────┘
                           │
                    ┌──────┴──────┐
                    │   Server    │
                    │  (server/)  │
                    └──────┬──────┘
                           │
              ┌────────────┼────────────┐
              │            │            │
        ┌─────┴─────┐ ┌───┴────┐ ┌────┴─────┐
        │   Store   │ │  CRDT  │ │  Audit   │
        │ (store/)  │ │ Repl.  │ │  Log     │
        └───────────┘ └────────┘ └──────────┘
```

## Project Structure

```
.
├── main.go                 # Entry point
├── store/                  # Core config store
│   ├── store.go            # Store + Encrypter
│   └── store_test.go       # Tests
├── crdt/                   # Multi-region replication
│   └── crdt.go             # Vector clocks + LWW registers
├── server/                 # HTTP server
│   └── server.go           # REST API + WebSocket
├── cmd/                    # CLI client
│   └── cli.go              # CLI implementation
├── terraform/              # Terraform provider
│   └── provider.go         # Provider scaffold + K8s manifests
└── web/                    # Web UI
    └── index.html          # Single-page app
```

## Testing

```bash
go test ./...
```

## License

MIT
