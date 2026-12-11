.DEFAULT_GOAL := help

export COMPOSE_PROJECT_NAME := ai-crm

.PHONY: help up down ps logs seed test integration-test

help:
	@printf '%s\n' 'up    Start the local demo without Auth0 and load sample data' 'down  Stop the stack and preserve data' 'ps    Show container status' 'logs  Follow stack logs' 'seed  Load demo workspace records' 'test  Run backend and frontend checks' 'integration-test  Run the backend test suite against local MongoDB'

up:
	docker compose up --build --detach --wait
	$(MAKE) seed

down:
	docker compose down

ps:
	docker compose ps

logs:
	docker compose logs --follow

seed:
	docker compose exec -T api /app/seed

test:
	docker compose build api web
	docker compose run --rm --no-deps \
		-e VITE_AUTH0_DOMAIN=tenant.example \
		-e VITE_AUTH0_CLIENT_ID=build-test \
		-e VITE_AUTH0_AUDIENCE=https://agency.example/api web npm run build

integration-test:
	docker compose run --build --rm backend-test
