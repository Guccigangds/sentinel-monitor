# Sentinel agent

A single static binary that reads CPU, memory, filesystem and network figures from the operating system and posts them to the Sentinel server. It opens no port and needs no elevated rights.

## Install

1. In the dashboard, open **Hosts → Add host** and copy the token. It is shown once.
2. Build the binary (Go 1.26 or later), or run `make agent` in the repository root for all platforms:

   ```sh
   cd agent
   CGO_ENABLED=0 go build -trimpath -o sentinel-agent ./cmd/agent
   ```

3. Check what it would send, without a server: `./sentinel-agent --print`

### Linux (systemd)

```sh
sudo install -m 0755 sentinel-agent /usr/local/bin/
sudo mkdir -p /etc/sentinel-agent
echo 'AGENT_SERVER_URL=https://sentinel.example.com' | sudo tee /etc/sentinel-agent/agent.env
sudo install -m 0600 /dev/null /etc/sentinel-agent/token
sudo sh -c 'cat > /etc/sentinel-agent/token'    # paste the token, press Enter, then Ctrl+D
sudo cp deploy/sentinel-agent.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now sentinel-agent
journalctl -u sentinel-agent -f
```

The unit runs under a throw-away user with a read-only view of the system. `LoadCredential` needs systemd 247 or later.

### Windows

In a terminal:

```powershell
$env:AGENT_SERVER_URL = "http://localhost:8090"
$env:AGENT_TOKEN = "snt_..."
.\sentinel-agent.exe
```

To start it with the machine, register a scheduled task from an administrator PowerShell. The token goes into a file only administrators and the system account can read:

```powershell
$dir = "$env:ProgramData\SentinelAgent"
New-Item -ItemType Directory -Force $dir | Out-Null
icacls $dir /inheritance:r /grant "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F"
Copy-Item .\sentinel-agent.exe $dir
Set-Content -Encoding ascii "$dir\token" "snt_..."
Set-Content -Encoding ascii "$dir\agent.yaml" "server_url: http://localhost:8090`ntoken_file: C:/ProgramData/SentinelAgent/token"
$action = New-ScheduledTaskAction -Execute "$dir\sentinel-agent.exe" -Argument "--config $dir\agent.yaml"
$settings = New-ScheduledTaskSettingsSet -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -ExecutionTimeLimit 0
Register-ScheduledTask SentinelAgent -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -User SYSTEM -Settings $settings
Start-ScheduledTask SentinelAgent
```

### Docker

`deployments/docker/docker-compose.agent.yml` runs the agent in a container. This is meant for trying things out: a container sees the CPU and memory of the Docker machine, but only its own network interface and no filesystems. Install the binary on hosts you really want to monitor.

## Configuration

Environment variables override the optional YAML file (`--config`, example in `deploy/agent.example.yaml`), whose keys are the same names in lower case without `AGENT_`.

| Variable | Default | Meaning |
|---|---|---|
| `AGENT_SERVER_URL` | required | Address of the server. HTTPS strongly recommended beyond localhost. |
| `AGENT_TOKEN` / `AGENT_TOKEN_FILE` | required | Token, or a file containing it |
| `AGENT_COLLECTION_INTERVAL` | `5s` | Between 1s and 1m |
| `AGENT_REQUEST_TIMEOUT` | `10s` | Limit per request |
| `AGENT_HOSTNAME` | system | Reported host name |
| `AGENT_INSTANCE_ID` | machine ID | Set it when cloned machines share an ID |
| `AGENT_CA_FILE` | | Extra certificate authority (PEM) |
| `AGENT_BUFFER_SIZE` | `360` | Batches kept while offline (30 min at 5 s) |
| `AGENT_PER_CORE_CPU` | `true` | One CPU series per core as well as the total |
| `AGENT_EXCLUDE_INTERFACES` | loopback, bridges, containers | Regular expression |
| `AGENT_EXCLUDE_MOUNTS` | | Regular expression |
| `AGENT_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## What it reports

| Metric | Type | Unit | Attributes |
|---|---|---|---|
| `system.cpu.utilization` | gauge | % | `cpu` = `total`, `0`, `1`, … |
| `system.memory.utilization` | gauge | % | |
| `system.memory.usage` | gauge | bytes | `state` = `used`, `available` |
| `system.memory.limit` | gauge | bytes | |
| `system.filesystem.utilization` | gauge | % | `mountpoint` |
| `system.filesystem.usage` | gauge | bytes | `mountpoint`, `state` = `used`, `free` |
| `system.filesystem.limit` | gauge | bytes | `mountpoint` |
| `system.network.throughput` | gauge | bytes/s | `direction` = `receive`, `transmit` |
| `system.network.io`, `.packets`, `.errors` | counter | | `device`, `direction` |
| `system.uptime` | gauge | s | |

**Missing is not zero.** A reading that cannot be taken is left out and logged; it is never replaced with 0. CPU utilization and throughput are differences between two readings, so they first appear on the second cycle, and are skipped once after a counter resets.

**Throughput** adds all interfaces that are not excluded. VPN and overlay adapters (Tailscale, ZeroTier, Hyper-V `vEthernet`) repeat traffic already counted on the physical adapter; exclude them if you use them.

## When the server is unreachable

Collection continues and batches queue in memory, the oldest being dropped once the buffer is full. Sending resumes with exponential backoff and jitter (1 s up to 1 min, or as the server asks through `Retry-After`), oldest batch first with original timestamps. Re-sending is safe because the server ignores samples it already has. Batches the server rejects as invalid are dropped and logged. After a 401 the agent keeps running and retries slowly, so rotating a token needs no more than a restart with the new one. The buffer does not survive a restart of the agent, and the server refuses samples older than one hour.

## Development

`go test ./...`, and `go run ./cmd/agent --print` for a single real reading.
