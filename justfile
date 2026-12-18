set dotenv-load

default:
    @just --list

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

# Build and start the site, API and Postgres containers
up:
    docker compose up -d --build

# Stop the containers (the database volume is kept)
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
