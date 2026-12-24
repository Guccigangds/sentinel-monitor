# Sentinel Observability

**A self-hosted infrastructure monitoring and observability platform.**

Sentinel is an open-source observability platform designed to monitor server infrastructure and application performance through lightweight monitoring agents and a centralized web dashboard.

## Features

- [ ] System Metrics Collection (CPU, Memory, Disk, Network)
- [ ] Multi-Server Monitoring
- [ ] Real-time Metrics Dashboard
- [ ] Historical Metrics Visualization
- [ ] Alert & Notification System
- [ ] Agent Health Monitoring

## Architecture

The platform consists of three main components:

- **Agent:** Collects system metrics from monitored servers.
- **Backend:** Handles metrics ingestion, processing, storage, and alert evaluation.
- **Frontend:** Provides a centralized monitoring dashboard.

## Tech Stack

| Component  | Technology        |
| ---------- | ----------------- |
| Frontend   | Vue 3, TypeScript |
| Backend    | Go, Gin           |
| Agent      | Go                |
| Database   | PostgreSQL        |
| Deployment | Docker            |

## Project Status

Currently under active development.

## License

MIT License
