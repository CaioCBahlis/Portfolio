default:
    @just --list

# Install dependencies
install:
    npm install

# Start the dev server
dev: install
    npm run dev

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
