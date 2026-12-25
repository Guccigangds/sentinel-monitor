# Production deployment

One Linux server with Docker Engine 24 or later and Compose 2.24 or later. Plan 2 CPU cores, 2 GB of memory, and disk space according to [performance.md](../performance.md).

## 1. Start

```sh
git clone https://github.com/Guccigangds/sentinel-monitor.git && cd sentinel-monitor
docker compose -f deployments/docker/docker-compose.yml -f deployments/docker/docker-compose.prod.yml up -d --build --wait
```

The second file marks cookies as Secure, limits memory, rotates logs and restarts services after a reboot. The dashboard then works **only over HTTPS**.

Compose reads settings such as `SENTINEL_PORT` from the environment or from `--env-file .env`. See [`.env.example`](../../.env.example).

## 2. Terminate TLS

Sentinel listens on `127.0.0.1:8090`. Put a reverse proxy on the same machine in front of it. With Caddy, which obtains certificates itself:

```
sentinel.example.com {
	reverse_proxy 127.0.0.1:8090 {
		flush_interval -1
	}
}
```

With nginx, inside your TLS `server` block:

```nginx
location / {
    proxy_pass http://127.0.0.1:8090;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_buffering off;        # live updates
    proxy_read_timeout 1h;
}
```

Leave `SENTINEL_BIND` at `127.0.0.1`. Docker publishes ports past host firewalls such as ufw, so `0.0.0.0` would expose the unencrypted port.

## 3. Create the administrator

```sh
docker compose -f deployments/docker/docker-compose.yml logs backend | grep -A2 "setup token"
```

Open the dashboard and enter the token. It changes at every restart until setup is done, and is useless afterwards.

## Backup

Two things belong together: the database, and the encryption key. Without the key, webhook URLs in a backup cannot be read and must be entered again.

```sh
C="docker compose -f deployments/docker/docker-compose.yml"
umask 077
$C exec -T postgres pg_dump -U sentinel -Fc sentinel > sentinel-$(date +%F).dump
docker run --rm -v sentinel_secrets:/s:ro alpine:3.24 cat /s/encryption_key > encryption_key.backup
```

Restore into a new installation. The key only takes effect before the first start:

```sh
export SENTINEL_ENCRYPTION_KEY="$(cat encryption_key.backup)"
$C up -d --wait postgres
$C exec -T postgres pg_restore -U sentinel -d sentinel < sentinel-2026-01-01.dump
$C up -d --build --wait
```

`docker compose down` keeps all data. **`docker compose down -v` deletes it**, including the generated secrets.

## Update

```sh
git pull
# take a backup, then repeat the command from step 1
```

Migrations run when the backend starts. While it restarts, agents buffer. To go back, restore the backup, or run `server migrate down N` with the *newer* image before starting the older one.

## Change the database password

`POSTGRES_PASSWORD` is only read on the first start. Later:

```sh
P=$(openssl rand -hex 32)
$C exec -T postgres psql -U sentinel -c "ALTER USER sentinel PASSWORD '$P'"
printf %s "$P" | docker run --rm -i -v sentinel_secrets:/s alpine:3.24 sh -c 'cat > /s/db_password'
$C restart backend
```

## Watch Sentinel itself

A monitoring system cannot report its own failure. Let something outside query `https://sentinel.example.com/health/ready`, which returns 503 when the database is unavailable.

## Checklist

- HTTPS works, and port 8090 is not reachable from other machines.
- The setup token has been used, and each person has an own account; viewers need no administrator role.
- A notification channel is configured and **Send test** arrived.
- Backups run, and one has been restored as a trial.
