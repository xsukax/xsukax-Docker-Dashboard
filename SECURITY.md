# Security

Run the dashboard on a private network or behind a TLS reverse proxy. Restrict access to the administrator during first-time setup, since the first person who reaches a fresh instance can create its account. Enable `SECURE_COOKIES=true` when browsers connect over HTTPS.

## Docker access

The web container runs as UID 65532 with a read-only root filesystem, no Linux capabilities, and no Docker socket. It receives a discovery snapshot containing container and network metadata. The collector uses fixed GET requests to Docker Engine and runs with host networking. Treat the collector's Docker socket access as host-administrator access. A read-only bind mount does not restrict Docker API methods. A Docker authorization plugin or a restricted socket proxy can enforce narrower API permissions.

## Access and data

The dashboard requires authentication by default. Enable public mode only if visitors may see its visible service names and endpoint addresses. Visibility rules affect the dashboard display. Use network and service-level permissions to control direct access.

The administrator password is stored as a salted PBKDF2-HMAC-SHA256 hash. Sessions use HttpOnly, SameSite=Strict cookies. The application checks request origin and CSRF tokens for settings changes. Keep the preferences volume and its backups private.

## Reporting a vulnerability

Use the repository's Security tab to report vulnerabilities privately. Include the application version, affected component, and steps to reproduce. Redact passwords and sensitive host details.
