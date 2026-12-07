# Go Seek Help

Go Seek Help searches a directory of Markdown files and answers questions with citations. It can return matching excerpts directly or use a local Ollama model to write answers from those excerpts. The admin interface shows query history and unanswered questions and lets you edit the documents that power search.

## Local development

Use Go 1.25 or later. Create the docs directory if needed and add at least one Markdown file to try search.

```sh
mkdir -p docs
go run . index
```

In a second terminal, start the web server and open http://localhost:8080.

```sh
go run . serve
```

To enable the admin dashboard and document editor, start the web server with an admin password and sign in at http://localhost:8080/admin. The default username is `admin`.

```sh
ADMIN_PASSWORD='your-local-admin-password' go run . serve
```

### Checks

```sh
go test ./...
go vet ./...
gofmt -l *.go
```

The tests cover indexing, retrieval, citations, follow-up questions, Ollama requests, query history, and document editing. Use Docker to run them on a machine without Go.

```sh
docker run --rm -v "$PWD:/src:ro" -w /src golang:1.26-alpine go test ./...
```

## How the app works

- `go-seek-help index` scans `DOCS_DIR` on startup and at each scan interval. It splits Markdown into searchable passages and publishes a JSON snapshot at `CORPUS_PATH`. Each passage retains its filename, heading, and starting line.
- `go-seek-help serve` loads the latest snapshot on demand and retains the last readable one if loading fails. Search ranks passages by question-term coverage, rarity, and frequency. Follow-up questions can use earlier turns to resolve references.
- When configured, Ollama receives the question, selected recent turns, and retrieved excerpts. The app supplies simple arithmetic from the excerpts when available and falls back to the retrieved passage if the model fails.
- Query history is stored as one JSON file per turn in `HISTORY_DIR`. It includes submitted text and is kept until removed. `/healthz` checks that the web server responds. `/readyz` checks that it has a readable corpus.

| Files | Responsibility |
| --- | --- |
| `main.go`, `server.go` | Command dispatch, HTTP startup, routes, and embedded UI |
| `corpus.go`, `markdown.go` | Document scans, Markdown passages, and snapshot storage |
| `search.go`, `followup.go`, `calculations.go` | Ranking, conversation context, and arithmetic |
| `ask.go`, `ollama.go` | Question handling and optional model answers |
| `history.go`, `admin.go`, `documents.go` | Query storage, admin reporting, and document editing |

## Configuration

Set environment variables in the shell for `go run` or the standalone binary. Docker Compose reads `.env` and passes the service settings declared in the Compose files.

| Setting | Default | Purpose |
| --- | --- | --- |
| `DOCS_DIR` | `docs` | Markdown directory |
| `CORPUS_PATH` | `data/corpus.json` | Snapshot shared by the indexer and web server |
| `SCAN_INTERVAL` | `15s` | Time between scans, as a positive Go duration |
| `HISTORY_DIR` | `data/queries` | Query history directory |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `ADMIN_USER` | `admin` | Admin username |
| `ADMIN_PASSWORD` | Empty | Admin password. An empty value disables admin routes |
| `OLLAMA_URL` | Empty | Base URL of the Ollama service. An empty value uses excerpt answers |
| `OLLAMA_MODEL` | `qwen2.5:1.5b` | Model tag |
| `WEB_PORT` | `8080` | Compose host port, bound to loopback |
| `SITE_DOMAIN` | `localhost` | Hostname used by the Compose Caddy service |

Compose sets the container docs path to `/docs`, the snapshot path to `/data/corpus/corpus.json`, and the history path to `/data/history`. The Compose volumes preserve the snapshot and history across container recreation.

## Run with Docker Compose

Install Docker Engine and the Compose plugin, then start the services and watch their logs.

```sh
mkdir -p docs
docker compose up --build -d
docker compose logs -f indexer web
```

Open http://localhost:8080. For admin access, set `ADMIN_PASSWORD` in `.env` and rerun `docker compose up -d`. Use `docker compose down` to stop the services.

### Add Ollama

Use the model override and pull the matching tag. Set `OLLAMA_MODEL` in `.env` to select a different model and substitute that tag in the pull command.

```sh
docker compose -f compose.yaml -f compose.llm.yaml up --build -d
docker compose -f compose.yaml -f compose.llm.yaml exec ollama ollama pull qwen2.5:1.5b
```

Include both `-f` arguments in subsequent Compose commands for this setup. Ollama runs one generation at a time and stores models in a named volume. For limited RAM, `qwen2.5:0.5b` uses less memory and may give less reliable answers to follow-up questions.

For local Go development with Ollama already running, pull the model with `ollama pull qwen2.5:1.5b` and start the web server with `OLLAMA_URL=http://localhost:11434 go run . serve`.

### Add HTTPS to a manual Compose deployment

Point the hostname at the server, allow inbound TCP ports 80 and 443, and set `SITE_DOMAIN=help.example.com` in `.env` alongside your admin credentials. Enable the Caddy profile when starting Compose.

```sh
docker compose --profile https up --build -d
```

Caddy obtains the HTTPS certificate when the hostname and ports are reachable. The direct application port stays bound to loopback.

## Deploy over SSH

Use an Ubuntu or Debian server with SSH access as root or as a user with passwordless sudo. Point the domain's DNS record at the server and allow inbound TCP ports 80 and 443 in your provider and server firewalls.

Run the deployment command from your local checkout.

```sh
mkdir -p docs
./deploy.sh --IP=203.0.113.10 --domain=help.example.com
```

Run `./deploy.sh` to enter both values interactively. If you supply one option, the script prompts for the other. A bare IP uses your normal SSH configuration. Pass `--IP=root@203.0.113.10` to specify the SSH user.

The script uploads your working tree's application files to `/srv/go-seek-help`, installs and starts the services, then checks the public HTTPS readiness endpoint. The first run seeds the server with your local `docs/`. Repeat the command to deploy source updates. Subsequent runs preserve the server's documents, `.env`, query history, and model downloads. Your local `.env` and `data/` are excluded from the upload.

Sign in at `https://help.example.com/admin` with username `admin`. Retrieve the generated password over SSH. If your SSH login is a non-root user, prefix the remote `grep` command with `sudo`.

```sh
ssh root@203.0.113.10 "grep '^ADMIN_PASSWORD=' /srv/go-seek-help/.env"
```

### Install from a checkout already on the server

Run the installer from the checkout on the server.

```sh
mkdir -p docs
sudo bash install.sh --domain help.example.com
```

The installer ensures Docker Engine, Buildx, and Compose are available, grants the containers access to `docs/`, generates an admin password if needed, downloads the configured Ollama model, and builds and starts the app. Docker restarts the services after a server reboot. Keep the checkout in place so the app can access its mounted docs directory.

Omit `--domain` on a fresh install for loopback-only access. Open an SSH tunnel from your computer and visit http://localhost:8080. If you set `WEB_PORT`, replace the final `8080` in the tunnel command.

```sh
ssh -L 8080:127.0.0.1:8080 user@your-server
```

Run `sudo grep '^ADMIN_PASSWORD=' .env` from the server checkout to retrieve the password. Rerun the installer after updating the checkout or changing `OLLAMA_MODEL` in the server's `.env`.

## Manage the knowledge base

Add UTF-8 Markdown files of up to 2 MiB under `docs/`. Nested paths such as `games/getting-started.md` work. The indexer picks up additions, changes, and deletions on its next scan.

To edit in the browser, sign in at `/admin`, select **Manage documents**, and open an existing file or choose **New document**. Edits are saved to the mounted `docs/` directory. Back up that directory and the history volume to retain your knowledge base and query records.

The installer grants the containers access automatically. For a manual Linux Compose or Kubernetes deployment, install the `acl` package if needed and run these commands against the mounted docs directory. Use `/srv/go-seek-help/docs` for the supplied Kubernetes manifests.

```sh
sudo find docs -type d -exec setfacl -m u:10001:rwx,d:u:10001:rwx {} +
sudo find docs -type f -iname '*.md' -exec setfacl -m u:10001:r {} +
```

## Deploy on Kubernetes

The included manifests target a single-node cluster such as K3s with a default StorageClass. The web server and indexer share a Pod. Query history uses a PersistentVolumeClaim, and the index is rebuilt from the mounted docs when the Pod starts.

1. Copy your Markdown files to `/srv/go-seek-help/docs` on the node and grant UID 10001 access using the commands above.
2. Build and push an image. Set that image for both containers in `deploy/kubernetes/app.yaml`, or use the standalone Kustomize CLI as shown below.

   ```sh
   docker build -t registry.example.com/go-seek-help:1 .
   docker push registry.example.com/go-seek-help:1
   (cd deploy/kubernetes && kustomize edit set image go-seek-help=registry.example.com/go-seek-help:1)
   ```

3. Create the admin secret and deploy. Enter your chosen password when prompted.

   ```sh
   printf 'Admin password: '
   stty -echo
   IFS= read -r admin_password
   stty echo
   printf '\n'
   printf '%s' "$admin_password" | kubectl create secret generic go-seek-help-admin --from-file=password=/dev/stdin
   unset admin_password
   kubectl apply -k deploy/kubernetes
   kubectl rollout status deployment/go-seek-help
   kubectl port-forward service/go-seek-help 8080:8080
   ```

   Open http://localhost:8080. For public access, point your cluster's HTTPS Ingress at port 8080 on the `go-seek-help` service.

### Add Ollama on Kubernetes

```sh
kubectl apply -f deploy/kubernetes/ollama.yaml
kubectl rollout status deployment/go-seek-help-ollama
kubectl exec deployment/go-seek-help-ollama -- ollama pull qwen2.5:1.5b
kubectl set env deployment/go-seek-help --containers=web \
  OLLAMA_URL=http://go-seek-help-ollama:11434 OLLAMA_MODEL=qwen2.5:1.5b
kubectl rollout status deployment/go-seek-help
```
