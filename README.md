# Echo

**A stateful, real-time terminal chat application served directly over SSH.**

Echo reimagines SSH, not just as a remote administration tunnel, but as a native, cryptographically authenticated transport layer for interactive Terminal User Interfaces (TUIs). Built in Go using the [Charm](https://charm.sh/) ecosystem (`Wish`, `Bubble Tea`, and `Lip Gloss`) backed by PostgreSQL, Echo delivers rich, stateful terminal applications without requiring users to install custom client binaries or manage browser sessions.

## Table of Contents

- [Rethinking SSH as an Application Transport](#rethinking-ssh-as-an-application-transport)
- [System & Infrastructure Architecture](#system--infrastructure-architecture)
  - [1. Network Topology & Blast-Radius Isolation](#1-network-topology--blast-radius-isolation)
  - [2. Zero-Disk Secret Injection & CI/CD Pipeline](#2-zero-disk-secret-injection--cicd-pipeline)
- [Security-by-Design Highlights](#security-by-design-highlights)
- [Current Application Architecture](#Current-Application-Architecture)
- [Roadmap: Unlearning Stateless Habits & Refactoring for Go](#roadmap-unlearning-stateless-habits--refactoring-for-go)
- [Engineering Reflection](#engineering-reflection)
- [Running Locally](#running-locally)


## Rethinking SSH as an Application Transport

Most developers treat SSH strictly as a remote shell for server maintenance. **Echo treats SSH as an application transport protocol.**

* **Zero Client Friction:** Anyone with an OpenSSH client (`ssh host -p 4242`) already has the runtime needed to connect, authenticate, and interact with a full-featured UI.
* **Built-In Cryptographic Identity:** Rather than bolting authentication onto an insecure transport, Echo leverages SSH's native key-exchange and host verification handshake from the very first packet.
* **Stateful, Persistent Sessions:** Unlike stateless HTTP request/response cycles, an SSH session maintains an open, bidirectional PTY stream, allowing a central Go concurrency hub to push live state updates directly to connected terminal viewports in real time.

---

## System & Infrastructure Architecture

Echo is deployed on a self-hosted Proxmox homelab designed around **blast-radius isolation**, **zero-disk secret management**, and **immutable container artifacts**.

### 1. Network Topology & Blast-Radius Isolation

Internal service-to-service communication is isolated on a private bridge network, while a mesh VPN overlay provides encrypted external access and automated TLS termination without exposing raw host ports to the public internet. (Still working on a way to expose it securely to the public internet.)

```mermaid
flowchart LR
    User([SSH Client]) -->|SSH over Encrypted Mesh| Edge[App Host: Staging / Prod]
    
    subgraph Private_LAN [Isolated Internal Network]
        direction TB
        Git[Self-Hosted Git & OCI Registry]
        Runner[CI Runner LXC]
        DB[(Shared PostgreSQL 17<br/>Logical DB Isolation)]
        
        Git -->|Webhook Trigger Workflow On Push| Runner
        Runner -->|Push Built Docker Images With Signed Tags| Git
        Runner -->|SSH Push Deploy| Edge
        Edge -->|Pull Image From Registry| Git
        Edge -->|scram-sha-256 /32 ACL| DB
    end
```

* **Environment Separation:** Staging and Production run on completely separate compute LXCs (`apps-staging` and `apps-prod`) so runaway development builds cannot impact live user sessions.
* **Database Isolation:** A single PostgreSQL 17 instance hosts logically isolated databases (`<app>_<env>_db`) owned by unprivileged, app-specific roles. Public access is revoked (`REVOKE ALL FROM PUBLIC`), and `pg_hba.conf` enforces strict `/32` host-level `scram-sha-256` authentication. Superuser credentials never enter CI.

### 2. Zero-Disk Secret Injection & CI/CD Pipeline

No `.env` files ever touch the disk of a deployment target. Secrets are fetched into ephemeral memory at deployment time and injected directly into the container runtime.

```mermaid
sequenceDiagram
    autonumber
    participant Dev as Developer
    participant Git as Forgejo (Git & Registry)
    participant CI as CI Runner (Podman)
    participant Vault as Infisical Cloud (Secrets)
    participant Host as Target Compute LXC

    Dev->>Git: Push to dev / main
    Git->>CI: Trigger Reusable Build Workflow
    CI->>CI: Build Distroless Non-Root Image
    CI->>Git: Push Built Image To Regestry
    CI->>Vault: Exchange Machine Identity for Short-Lived Token
    Vault-->>CI: Return Masked Ephemeral Token
    CI->>Host: SCP Compose Manifest + SSH Deploy (non-root user)
    Host->>Vault: infisical run --env=<env> -- docker compose up
    Note over Host: Secrets injected directly into container RAM.<br/>Zero .env files written to disk.
```

---

## Security-by-Design Highlights

| Layer | Engineering Choice | Security Benefit |
| :--- | :--- | :--- |
| **Container Runtime** | `gcr.io/distroless/static:nonroot` (`UID 65532`) | Zero shell, package manager, or OS utilities inside the container; drastically reduces attack surface. |
| **Stateful Persistence** | Pre-provisioned host volumes (`chown 65532:65532`, `chmod 700`) | Preserves SSH server host keys across container recreations without relaxing non-root container constraints. |
| **Secret Management** | Runtime memory injection via `infisical run` | Eliminates stale `.env` files on host filesystems and prevents accidental secret leakage in backups or logs. |
| **CI/CD Hygiene** | Reusable `workflow_call` templates & planned ephemeral test DBs | Prevents pipeline drift across environments and isolates automated integration tests from live data. |

## Planned Security Improvements

| Area                       | Current State / Trade-Off                                                                               | Planned Improvement                                                                                                                                           |
| :------------------------- | :------------------------------------------------------------------------------------------------------ | :------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **Deploy User Privileges** | `deploy` user lacks `sudo` but belongs to the `docker` group (effectively root-equivalent on that LXC). | Migrate to **rootless Docker / Podman** and maybe lock down CI SSH keys with `restrict,command="..."` forced commands so CI can only trigger vetted deploy scripts. |

---

## Current Application Architecture

Echo bridges an event-driven terminal UI with an asynchronous message-passing backend:

* **SSH Gateway (`app/`):** Initializes the Charm `Wish` SSH server, manages host key persistence, and binds a dedicated `Bubble Tea` program instance to each incoming PTY session.
* **TUI Layer (`tui/`):** Implements the Elm Architecture (`Model -> Update -> View`) for authentication forms, keybindings, and scrollable chat viewports styled with `Lip Gloss`.
* **Concurrency Hub (`workers/`):** A centralized Go channel hub that registers active user sessions and broadcasts incoming messages across connected clients.
* **Data Layer (`db/`):** Uses `sqlc` to compile raw SQL queries into type-safe Go code alongside versioned PostgreSQL migrations.

---

## Roadmap: Unlearning Stateless Habits & Refactoring for Go

> **The Next Major Milestone:** Refactoring Echo from a NestJS-inspired layered layout into an idiomatic, domain-driven Go architecture built specifically for stateful concurrency.

Coming from a TypeScript/NestJS background, the initial version of Echo inadvertently forced **stateless HTTP patterns** (rigid `services/` and `repository/` layers designed for short-lived request/response lifecycles) onto a **stateful, long-lived Go application**.

The upcoming architectural refactor focuses on aligning the codebase with Go's strengths and SSH's persistent nature:

1. **Idiomatic Go Package Boundaries:** Moving away from framework-style horizontal folders (`services/`, `utils/`, `types.go`) toward cohesive, domain-oriented packages (`internal/chat`, `internal/session`, `internal/auth`) where interfaces are defined by consumers, not producers.
2. **Session-First Lifecycle Management:** Redesigning how user state, `context.Context` cancellation, and graceful shutdowns propagate when an SSH client disconnects abruptly, treating every connection as a first-class stateful actor rather than a stateless API caller.
3. **Decoupling TUI State from Hub Mechanics:** Cleanly separating `Bubble Tea` UI rendering concerns from the underlying pub/sub message broker so the core chat engine can be tested independently of terminal I/O.
4. **SSH-Native Identity & Banning:** Replace the TUI login/signup flow with native SSH public-key authentication, backed by a lightweight banlist based on public key fingerprints and IP addresses, to drop abusive connections at the handshake layer.

---

## Engineering Reflection

Building Echo has been the most impactful project of my engineering journey so far. What started as a fun experiment to reimagine SSH and understand the protocol at a fundamental level ended up exposing major blind spots in how I design and structure software, pointing me directly toward the architectural lessons I always had a hunch I needed, even when I couldn't quite put a name to them.

Along the way, Echo gave me a real proving ground to design and automate security across both the application architecture and the infrastructure running it, keeping security in mind from end to end rather than bolting it on afterward.

Next, I'm excited to dive deep into Domain-Driven Design (DDD) and clear component boundaries, learning how to decouple core logic so every part of the system can be tested independently and thoroughly, pushing me toward building truly reliable, elegant software.

---

## Running Locally

### Prerequisites
* Go `1.24+`
* PostgreSQL `16` (or Docker Compose)

### Quick Start
1. **Use the .env.examples provided to test it:**
   ```bash
   cp .env.db.example .env.db && cp .env.example .env
   ```
2. **Start PostgreSQL:**
   ```bash
   docker compose up -d postgres
   ```
3. **Run the SSH server:**
   ```bash
   go run main.go
   ```
4. **Connect via any SSH client:**
   ```bash
   ssh localhost -p 4242
   ```

<sub>*Note: AI was used to help structure, polish, and illustrate this README based on my own code, engineering notes, and design decisions.*</sub>