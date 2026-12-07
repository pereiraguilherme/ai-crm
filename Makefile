.DEFAULT_GOAL := help

.PHONY: help up down ps logs seed test integration-test

help:
	@printf '%s\n' 'up    Build and start the local stack' 'down  Stop the stack and preserve data' 'ps    Show container status' 'logs  Follow stack logs' 'seed  Load demo staff identities' 'test  Run backend and frontend checks' 'integration-test  Run the backend test suite against local MongoDB'

up:
	docker compose up --build --detach --wait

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
	docker compose run --rm --no-deps web npm run build

integration-test:
	docker compose run --build --rm backend-test
