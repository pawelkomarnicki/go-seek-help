# Go Seek Help

This application is a full-text search and semi-LLM implementation in Go of a help system based on Markdown files.

## Application architecture

The documentation used for the search engine and LLM is placed in the docs folder in a flexible multi-directory structure. These documents are read, analyzed, and processed by the application in order to create the corpus for the knowledge.

A backend service analyzes, processes, and stores the knowledge corpus in a machine-readable and optimized state that will be used by the front-end application.

Front-end application handles user queries: questions, followups, and reasoning chain.

Administrative front-end application stores and shows the queries, answers, and the reasoning chain, as well as statistics, and missing knowledge topics.

## Features

Users can ask the questions in natural language and get a natural language answer with options to follow up and explanation.

New documents can be added and automatically scanned, analyzed, and processed into the knowledge corpus.

Application backend stores queries and potential "missing topics" for the knowledge that is missing in the corpus and should be added to complete the knowledge base.

## Deploy over SSH

Run this command from your local checkout.

```sh
./deploy.sh --IP=203.0.113.10 --domain=help.example.com
```

Run `./deploy.sh` to enter both values interactively. If you supply one option, the script prompts for the other.

Use an Ubuntu or Debian server with SSH access as root or as a user with passwordless sudo. Pass `--IP=root@203.0.113.10` to specify the SSH user. A bare IP uses your normal SSH configuration. Point the domain's DNS record at the server and allow inbound TCP ports 80 and 443 in your provider and server firewalls before deploying.

The script uploads the source from your local working tree to `/srv/go-seek-help`, runs the server installer, and checks the public HTTPS readiness endpoint. The first deployment seeds the server with your local `docs/`. Repeat the same command to deploy source updates. Subsequent runs preserve the server's documents, `.env`, query history, and model downloads. Your local `.env` and `data/` are excluded from the upload.

Sign in at `https://help.example.com/admin` as `admin`. Retrieve the generated password with this SSH command.

```sh
ssh root@203.0.113.10 "grep '^ADMIN_PASSWORD=' /srv/go-seek-help/.env"
```

If you connect as a non-root user, prefix the remote `grep` command with `sudo`.

## Install from a checkout already on the server

Copy this repository to your Ubuntu or Debian server, open a shell there, and run from the checkout.

```sh
sudo bash install.sh
```

The installer checks Docker Engine, Buildx, and Compose and installs missing components. It generates an admin password in `.env` when none is configured, downloads the configured Ollama model (`qwen2.5:1.5b` by default), builds the app, and waits for the web service to become ready. Docker restarts the services after a server reboot. Keep the checkout on the server because the indexer reads its `docs/` directory.

For a public server, point your hostname at the VPS, allow inbound TCP ports 80 and 443, and run:

```sh
sudo bash install.sh --domain help.example.com
```

Caddy obtains the HTTPS certificate when DNS and the ports are reachable. Open `https://help.example.com` to use the app.

Without a hostname, the app binds to the server’s loopback interface. Run this from your computer, replacing `user@your-server` with your SSH login, then open http://localhost:8080. If you set `WEB_PORT`, replace the final `8080` with that value.

```sh
ssh -L 8080:127.0.0.1:8080 user@your-server
```

Add `/admin` to the app URL to sign in. The username defaults to `admin`. To view the generated password, run `sudo grep '^ADMIN_PASSWORD=' .env` from the server checkout. If `/admin` returns 404, rerun `sudo bash install.sh` from an updated checkout to configure any missing password and recreate the web container with it.

Rerun the same installer after updating the checkout. It reuses existing credentials, volumes, and model downloads. To change the model, set `OLLAMA_MODEL` in `.env` before rerunning it.

## Manage knowledge in the browser

Sign in at `/admin` and select **Manage documents**. Choose a Markdown file to view or edit it, or select **New document**. Use a relative filename such as `games/getting-started.md` to create a file inside a subfolder. Saved documents live in the same `docs/` folder as files you add on disk. The indexer picks up changes on its next scan, normally within 15 seconds.

The server installer grants the containers access to the docs directory automatically. For a manual Linux Compose or Kubernetes deployment, install the `acl` package if needed and run these commands against the mounted docs directory. Use `/srv/go-seek-help/docs` for the supplied Kubernetes manifests.

```sh
sudo find docs -type d -exec setfacl -m u:10001:rwx,d:u:10001:rwx {} +
sudo find docs -type f -iname '*.md' -exec setfacl -m u:10001:r {} +
```

## Launch with Docker Compose

Install Docker Engine with the Compose plugin and run these commands from the repository root.

```sh
docker compose up --build -d
docker compose logs -f indexer web
```

Open http://localhost:8080. Add `.md` files anywhere under `docs/`. The indexer checks for additions, edits, and deletions every 15 seconds and the web process picks up each successful index automatically. Use `docker compose down` to stop the services. The named volumes persist the corpus and query history.

To enable administration, create a local `.env` file with a strong `ADMIN_PASSWORD` and optionally set `ADMIN_USER` (defaults to `admin`). Run `docker compose up -d` again, then visit `/admin`. The dashboard shows questions, answers, retrieval explanations, totals, and repeated questions the corpus could not answer. Query history contains the submitted text and is retained until you remove it.

### Public HTTPS on a VPS

Copy the repository and your docs to the server. Point your domain at the VPS, allow inbound TCP ports 80 and 443, and add `SITE_DOMAIN=help.example.com` to `.env` along with your admin credentials. Start the optional Caddy service for HTTPS.

```sh
docker compose --profile https up --build -d
```

The app is then available at `https://help.example.com`. Compose keeps the direct web port bound to loopback. Back up the docs directory and the Compose history volume to retain the knowledge base and query records.

## Launch on Kubernetes

The included manifests target a single-node cluster such as K3s on a VPS with a default StorageClass. The web service and indexer share a Pod. Query history uses a PersistentVolumeClaim and the index is rebuilt from the docs when the Pod starts.

1. Copy your Markdown files and their directory structure to `/srv/go-seek-help/docs` on the Kubernetes node. Grant UID 10001 the docs-folder permissions below on the Kubernetes node so the viewer and editor can read and write the mounted files.
2. Build the image, push it to a registry your node can pull from, and replace the image used by both containers. Substitute your registry below.

   ```sh
   docker build -t registry.example.com/go-seek-help:1 .
   docker push registry.example.com/go-seek-help:1
   (cd deploy/kubernetes && kustomize edit set image go-seek-help=registry.example.com/go-seek-help:1)
   ```

   The edit command uses the standalone Kustomize CLI. You can also edit both `image` fields in `deploy/kubernetes/app.yaml` directly.

3. Create the admin secret and deploy. Read the strong password you chose into a shell variable without putting it in your shell history.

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

   Open http://localhost:8080. For public access, point your cluster’s HTTPS Ingress at service `go-seek-help` on port 8080.

## Local development and tests

Use Go 1.25 or later. Run the two processes in separate terminals.

```sh
go run . index
go run . serve
```

Open http://localhost:8080. Local data defaults to `data/`. Run `go test ./...` for tests covering Markdown ingestion, automatic index refresh, search, follow-ups, citations, query history, and admin access. You can also run the tests using Docker.

```sh
docker run --rm -v "$PWD:/src:ro" -w /src golang:1.26-alpine go test ./...
```

By default, the answer engine ranks Markdown passages and returns the best match. The optional local model described below writes conversational answers from the retrieved passages. Related headings can suggest follow-up questions. The web service and indexer use `CORPUS_PATH` to locate the shared snapshot. You can also set `DOCS_DIR`, `SCAN_INTERVAL`, `HISTORY_DIR`, and `LISTEN_ADDR` to override the defaults. The scanner accepts Markdown files up to 2 MiB.

## Enable natural-language answers with Ollama

The chat keeps recent turns so you can ask questions like “What can I make with that?” The indexer finds relevant Markdown passages. With Ollama enabled, a local language model turns those passages into a conversational answer. Expand **Sources** to see the excerpts used. The web service falls back to the retrieved excerpt if the model is unavailable.

You can ask the model to combine facts and calculate results from the docs. For example, “If a monument covers nine spaces and needs five matching resources, how many spaces can be plastic?” The app computes dimension products and fraction percentages or remainders from retrieved passages and supplies them to the model. The answer can include the equation, units, and any assumptions.

### Docker Compose

Start Ollama using the included override and download the default model. The default model, `qwen2.5:1.5b`, is a 986 MB download. For a Hetzner CX23 with 2 shared vCPUs and 4 GB RAM, use this Compose setup. Ollama processes one generation at a time, and the app uses two inference threads and a 4,096-token context to limit CPU and memory use. For more headroom on a busy server, set `OLLAMA_MODEL=qwen2.5:0.5b` in `.env` and pull that tag instead. The smaller model may be less reliable on follow-up questions.

```sh
docker compose -f compose.yaml -f compose.llm.yaml up --build -d
docker compose -f compose.yaml -f compose.llm.yaml exec ollama ollama pull qwen2.5:1.5b
```

Open http://localhost:8080. Keep both `-f` arguments for later Compose commands. Add `--profile https` before `up` to enable the HTTPS service on your VPS. Set `OLLAMA_MODEL` in `.env` and pull the matching tag to use a different model. The model service is reachable inside Compose and stores its downloads in a named volume.

### Kubernetes

After deploying the base app, deploy the optional model service, download the model, and configure the web container to use it.

```sh
kubectl apply -f deploy/kubernetes/ollama.yaml
kubectl rollout status deployment/go-seek-help-ollama
kubectl exec deployment/go-seek-help-ollama -- ollama pull qwen2.5:1.5b
kubectl set env deployment/go-seek-help --containers=web \
  OLLAMA_URL=http://go-seek-help-ollama:11434 OLLAMA_MODEL=qwen2.5:1.5b
kubectl rollout status deployment/go-seek-help
```

For local development with an existing Ollama instance, pull the model and run the indexer in a separate terminal. To enable the admin area and document editor, set a password when starting the web process. Replace the example password with your own.

```sh
ADMIN_PASSWORD='your-local-admin-password' OLLAMA_URL=http://localhost:11434 go run . serve
```

Open `http://localhost:8080/admin` and sign in as `admin`. Direct `go run` reads environment variables from the shell. Docker Compose loads `.env` separately. The app sends the question, relevant recent turns, and retrieved excerpts to the configured Ollama endpoint.
