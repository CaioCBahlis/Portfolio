set dotenv-load

local := "docker compose -f compose.yaml -f compose.local.yaml"
server := "caio@inyourhouseilongtobe.taile93bba.ts.net"
export POSTGRES_PORT := "5433" # on this machine; 5432 is often taken

default:
    @just --list

# Run everything in containers (site, API, Postgres) on http://localhost:8080
all:
    {{local}} up -d --build --wait
    @echo "Running on http://localhost:8080 (stop with: just down)"

# Live-reload the site and the Go API together on http://localhost:4321
[parallel]
watch: dev watch-api

# Live-reload the Go API only, on :8080
watch-api: db
    cd api && go run github.com/air-verse/air@v1.68.0

# Install dependencies
install:
    npm install

# Start the dev server
dev: install
    npm run dev

# Run the Go API on :8080 (reads .env; `just dev` proxies /api to it)
api: db
    cd api && go run .

# Start only Postgres, on localhost:5433
db:
    {{local}} up -d --wait db

# Show the latest guestbook notes
notes:
    docker compose exec db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT id, created_at::timestamp(0), name, city, note FROM guestbook_notes ORDER BY id DESC LIMIT 20"'

# Take a note off the wall: just delete-note 12
delete-note id:
    docker compose exec db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "DELETE FROM guestbook_notes WHERE id = $1::bigint RETURNING id, name, note"' sh '{{id}}'

# Show the latest songs visitors added to the playlist
songs:
    docker compose exec db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT id, created_at::timestamp(0), added_by, title, artist, synced_at IS NOT NULL AS on_spotify FROM song_suggestions ORDER BY id DESC LIMIT 20"'

# Forget a song (remove it from the Spotify playlist in the app too): just delete-song 12
delete-song id:
    docker compose exec db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "DELETE FROM song_suggestions WHERE id = $1::bigint RETURNING id, title, artist"' sh '{{id}}'

# Run the Go tests
test-api:
    cd api && go vet ./... && go test -race ./...

# Same containers as on the server: no ports published, nginx reaches them
up:
    docker compose up -d --build

# Send this folder to the homelab, then rebuild and restart the live site there
re-deploy:
    rsync -az --delete --exclude=.git --exclude='.env*' --exclude=.DS_Store --exclude=.claude --exclude=/node_modules --exclude=/dist --exclude=/.astro --exclude=/api/tmp ./ {{server}}:portfolio/
    ssh {{server}} 'cd portfolio && flock /tmp/portfolio-deploy.lock docker compose up -d --build --wait && curl -fsS http://localhost:8080/api/health'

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
