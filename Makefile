.PHONY: compose-up compose-down

compose-up:
	docker compose up --build

compose-down:
	docker compose down
