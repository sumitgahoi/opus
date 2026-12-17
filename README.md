# Opus

Personal music library server. PostgreSQL stores the durable catalog, explicit OIDC identity bindings, and append-only action log. Clients synchronize their own playback and offline caches.

Docker Compose is the only supported deployment. Copy `.env.example` to `.env`, configure the mounted music directory, protected PostgreSQL connection file, and OIDC settings, then:

```bash
docker compose --env-file .env config --quiet
docker compose --env-file .env up -d --build
```

Source music is read-only. Mount NAS storage on the host before starting the container; NAS deployments need a mount-ordered supervisor with Docker restart disabled. Protect the unauthenticated `/inventory.json` and `/rescan` maintenance routes at ingress; do not publish them to the internet. Public HTTPS is supplied by your deployment.

Configuration, access controls, and durability: [REQUIREMENTS.md](REQUIREMENTS.md#release-and-service). PostgreSQL migrations preserve existing data; ordinary updates never reset it. No public registry image is published yet; build locally or supply an operator-managed image tag.
