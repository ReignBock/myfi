# Deploy myFi

myFi runs as one container image. It needs a PostgreSQL database, an OIDC provider, and a reverse proxy that ends TLS.

## Settings

Set each setting as an environment variable.

| Variable | Default | Meaning |
| --- | --- | --- |
| `MYFI_PUBLIC_URL` | required | The URL people open, for example `https://myfi.example.com`. Scheme, host, and optional port only. Use `https`; `http` works only for `localhost`, `127.0.0.1`, and `::1`. |
| `MYFI_DATABASE_URL` | required | The PostgreSQL connection URL, for example `postgres://myfi:password@db:5432/myfi`. |
| `MYFI_OIDC_ISSUER` | required | The OIDC provider's issuer URL, for example `https://id.example.com`. Use `https`; `http` works only for `localhost`, `127.0.0.1`, and `::1`. |
| `MYFI_OIDC_CLIENT_ID` | required | The client ID of the OIDC client. |
| `MYFI_OIDC_CLIENT_SECRET` | required | The client secret of the OIDC client. |
| `MYFI_API_AUDIENCE` | required | The audience of API access tokens, for example `myfi-api`. It must differ from `MYFI_OIDC_CLIENT_ID`. |
| `MYFI_OIDC_USER_GROUPS` | required | Comma-separated groups whose members use myFi, for example `family`. |
| `MYFI_OIDC_ADMIN_GROUPS` | none | Comma-separated groups whose members sign in as administrators, for example `myfi-admins`. |
| `MYFI_OIDC_GROUPS_CLAIM` | `groups` | The claim that holds the user's groups. |
| `MYFI_TIMEZONE` | `UTC` | The IANA time zone that sets month boundaries and recurring bill dates, for example `Europe/Berlin`. `Local` is not accepted. |
| `MYFI_TRUSTED_PROXIES` | none | Comma-separated CIDRs or IP addresses of the reverse proxy. myFi reads forwarded headers only from these addresses. |
| `MYFI_ENCRYPTION_KEY` | none | A base64 key of 32 bytes. It encrypts stored bank credentials. Setting it enables bank sync. See [Bank sync](#bank-sync). |
| `MYFI_LISTEN_ADDR` | `:8080` | The address and port the server listens on. |
| `MYFI_LOG_LEVEL` | `info` | One of `debug`, `info`, `warn`, `error`. |

To read a setting from a file, set `MYFI_<NAME>_FILE` to the file's path instead of `MYFI_<NAME>`, for example `MYFI_OIDC_CLIENT_SECRET_FILE=/run/secrets/oidc_client_secret`.

## Bank sync

1. Generate a key: `head -c 32 /dev/urandom | base64`.
2. Set `MYFI_ENCRYPTION_KEY`, or `MYFI_ENCRYPTION_KEY_FILE` for a file that holds the key.
3. Allow outbound HTTPS from the server to the SimpleFIN Bridge host named in each setup token.

Without the key, manual accounts work and connecting SimpleFIN answers 409. Losing or changing the key means reconnecting every SimpleFIN connection.

## OIDC client setup

1. In the OIDC provider, create a confidential client that uses the authorization code flow.
2. Set its redirect URL to `<public URL>/auth/callback`, for example `https://myfi.example.com/auth/callback`.
3. Set `MYFI_OIDC_ISSUER`, `MYFI_OIDC_CLIENT_ID`, and `MYFI_OIDC_CLIENT_SECRET` from the client.
4. Create an API resource with the audience `myfi-api`.
5. Add four permissions to the API resource: `read:splits`, `write:splits`, `read:accounts`, and `write:accounts`.
6. Configure the provider to issue access tokens for the API resource as signed JWTs, with the granted permissions in the `scope` claim.
7. Set `MYFI_API_AUDIENCE` to the API resource's audience.
8. Create a user group, for example `family`, and add each person who uses myFi.
9. Set `MYFI_OIDC_USER_GROUPS` to that group.
10. Create an admin group, for example `myfi-admins`, and add each administrator login. Use logins that are not in a user group.
11. Set `MYFI_OIDC_ADMIN_GROUPS` to that group.
12. Configure the provider to send the user's groups as a list of names in a claim of the ID token, the access token, or the userinfo response.
13. Set `MYFI_OIDC_GROUPS_CLAIM` to that claim's name if it is not `groups`.

## AI apps (MCP)

myFi serves MCP at `<public URL>/mcp`.

1. In the OIDC provider, create a public client for AI apps. It has no secret and requires PKCE.
2. Set the client's callback URL to `http://localhost:8765/callback`.
3. Give the user group access to the client.
4. Create a second API resource whose audience is `<public URL>/mcp`, for example `https://myfi.example.com/mcp`.
5. Add the same four permissions to it: `read:splits`, `write:splits`, `read:accounts`, and `write:accounts`.
6. Configure the provider to issue access tokens for this resource as signed JWTs, with the granted permissions in the `scope` claim.
7. Give the client user-delegated access to the resource, and give the user group access to the resource.
8. Give each person the client ID. They run `claude mcp add --transport http --client-id <client ID> --callback-port 8765 myfi <public URL>/mcp`.
9. Tell each person to turn on Allow AI access in Profile, then follow Connect an AI app under Help.

## Reverse proxy

1. End TLS at the reverse proxy for the host in `MYFI_PUBLIC_URL`.
2. Forward all requests to myFi's one HTTP port, `8080`.
3. Send the `X-Forwarded-For` and `X-Forwarded-Proto` headers.
4. Set `MYFI_TRUSTED_PROXIES` to the proxy's address or network.

Caddy example:

```
myfi.example.com {
	reverse_proxy myfi:8080
}
```

## Health endpoints

| Endpoint | Answers |
| --- | --- |
| `GET /healthz` | `200` while the server runs. Use it for the liveness check. |
| `GET /readyz` | `200` when the database answers, `503` when it does not. Use it for the readiness check. |

The image has no shell, so run the checks from the orchestrator over HTTP.

## Image tags

| Tag | Example |
| --- | --- |
| Latest release | `ghcr.io/reignbock/myfi:latest` |
| Major version | `ghcr.io/reignbock/myfi:1` |
| Minor version | `ghcr.io/reignbock/myfi:1.2` |
| Full version | `ghcr.io/reignbock/myfi:1.2.3` |

1. Deploy the major version tag.
2. To upgrade, back up the database (see below), then pull the new image and recreate the container. myFi applies database migrations when it starts.

   ```sh
   docker compose pull myfi
   docker compose up -d myfi
   ```

## Backup and restore

The PostgreSQL database holds all of myFi's data. These commands use the compose example below.

Back up:

```sh
docker compose exec -T db pg_dump -U myfi -Fc myfi > myfi-$(date +%F).dump
```

Copy the encryption key to where the backups are kept:

```sh
sudo cp secrets/encryption_key myfi-encryption-key
```

Restore:

Put the same encryption key in `secrets/encryption_key` first.

```sh
docker compose stop myfi
docker compose exec -T db pg_restore -U myfi -d myfi --clean --if-exists < myfi-2026-01-31.dump
docker compose start myfi
```

## Compose example

1. Create the secret files:

   ```sh
   mkdir secrets
   tr -dc 'a-z0-9' < /dev/urandom | head -c 32 > secrets/db_password
   printf 'postgres://myfi:%s@db:5432/myfi\n' "$(cat secrets/db_password)" > secrets/database_url
   printf '%s\n' '<client secret>' > secrets/oidc_client_secret
   head -c 32 /dev/urandom | base64 > secrets/encryption_key
   chmod 600 secrets/*
   sudo chown 65532 secrets/database_url secrets/oidc_client_secret secrets/encryption_key
   ```

   With rootless Docker, give the three files to the container's mapped uid instead:

   ```sh
   sudo chown $(( $(grep "^$USER:" /etc/subuid | cut -d: -f2) + 65531 )) secrets/database_url secrets/oidc_client_secret secrets/encryption_key
   ```

2. Save the Caddy example above as `Caddyfile`.
3. Save this as `compose.yaml`:

   ```yaml
   services:
     db:
       image: postgres:17
       environment:
         POSTGRES_USER: myfi
         POSTGRES_DB: myfi
         POSTGRES_PASSWORD_FILE: /run/secrets/db_password
       secrets: [db_password]
       volumes:
         - db:/var/lib/postgresql/data
       healthcheck:
         test: ["CMD", "pg_isready", "-h", "127.0.0.1", "-U", "myfi", "-d", "myfi"]
         interval: 5s
         timeout: 5s
         retries: 12
       networks: [myfi]
       restart: unless-stopped

     myfi:
       image: ghcr.io/reignbock/myfi:1
       depends_on:
         db:
           condition: service_healthy
       environment:
         MYFI_PUBLIC_URL: https://myfi.example.com
         MYFI_DATABASE_URL_FILE: /run/secrets/database_url
         MYFI_OIDC_ISSUER: https://id.example.com
         MYFI_OIDC_CLIENT_ID: myfi
         MYFI_OIDC_CLIENT_SECRET_FILE: /run/secrets/oidc_client_secret
         MYFI_API_AUDIENCE: myfi-api
         MYFI_OIDC_USER_GROUPS: family
         MYFI_OIDC_ADMIN_GROUPS: myfi-admins
         MYFI_TIMEZONE: Europe/Berlin
         MYFI_TRUSTED_PROXIES: 172.30.0.0/24
         MYFI_ENCRYPTION_KEY_FILE: /run/secrets/encryption_key
       secrets: [database_url, oidc_client_secret, encryption_key]
       networks: [myfi]
       restart: unless-stopped

     proxy:
       image: caddy:2
       ports: ["80:80", "443:443"]
       volumes:
         - ./Caddyfile:/etc/caddy/Caddyfile:ro
         - caddy:/data
       networks: [myfi]
       restart: unless-stopped

   networks:
     myfi:
       ipam:
         config:
           - subnet: 172.30.0.0/24

   secrets:
     db_password:
       file: ./secrets/db_password
     database_url:
       file: ./secrets/database_url
     oidc_client_secret:
       file: ./secrets/oidc_client_secret
     encryption_key:
       file: ./secrets/encryption_key

   volumes:
     db:
     caddy:
   ```

4. Start it:

   ```sh
   docker compose up -d
   ```
