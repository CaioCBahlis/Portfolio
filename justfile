set dotenv-load

default:
    @just --list

# Run everything in containers (site, API, Postgres) on http://localhost:8080
all:
    docker compose -f compose.yaml -f compose.local.yaml up -d --build --wait
    @echo "Running on http://localhost:8080 (stop with: just down)"

# Live-reload the site and the Go API together on http://localhost:4321
[parallel]
watch: dev watch-api

# Live-reload the Go API only, on :8080
watch-api:
    cd api && go run github.com/air-verse/air@v1.68.0

# Install dependencies
install:
    npm install

# Start the dev server
dev: install
    npm run dev

# Run the Go API on :8080 (reads .env; `just dev` proxies /api to it)
api:
    cd api && go run .

# Run the Go tests
test-api:
    cd api && go vet ./... && go test -race ./...

# Same containers as on the server: no ports published, nginx reaches them
up:
    docker compose up -d --build

# Stop the containers started by `all` or `up` (the database volume is kept)
down:
    docker compose down

# Type-check and build for production
build: install
    npm run build

# Preview the production build
preview: build
    npm run preview

# Type-check only
check:
    npx astro check

# Remove build output and caches
clean:
    rm -rf dist .astro
