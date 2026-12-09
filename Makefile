
.PHONY: proto lint fmt vet workflowcheck test test-race test-coverage coverage-html build \
        ci up down logs run-app run-account mocks \
        run-thirdparty run-worker migrate-up migrate-status migrate-down \
		docker-build docker-build-migration docker-run docker-stop docker-network

proto:
	buf lint
	buf generate

lint:
	buf lint

fmt:
	gofmt -w ./cmd ./internal

vet:
	go vet ./...

workflowcheck:
	workflowcheck ./...

test:
	go test ./...

test-race:
	go test -race ./...

test-coverage:
	go test -coverprofile=coverage.out \
		./internal/application/service/... \
		./internal/application/domain/... \
		./internal/application/repository/... \

coverage-html:
	go tool cover -html=coverage.out

mocks:
	mockery --config .mockery.yml

build:
	go build ./...

ci: lint vet workflowcheck test-race build

# Set DATABASE_URL in the shell. These targets do not load .env.
migrate-up migrate-status migrate-down: export GOOSE_DBSTRING = $(DATABASE_URL)
migrate-up migrate-status migrate-down: export GOOSE_DRIVER = postgres

migrate-up:
	go tool goose -env none -dir migrations up

migrate-status:
	go tool goose -env none -dir migrations status

# Destructive: use only with disposable development/test data.
migrate-down:
	go tool goose -env none -dir migrations down

up:
	docker compose up -d --wait --wait-timeout 120

down:
	docker compose down

logs:
	docker compose logs -f --tail=100

# Run individual services
run-app:
	go run ./cmd/application

run-account:
	go run ./cmd/account

run-thirdparty:
	go run ./cmd/thirdparty

run-worker:
	go run ./cmd/worker

# Run all services concurrently
run:
	$(MAKE) -j4 run-app run-account run-thirdparty run-worker




# For Docker
docker-network:
	docker network inspect onboarding-network > /dev/null 2>&1 || docker network create onboarding-network

docker-build:
	docker build --build-arg APP=application -t onboarding-application .
	docker build --build-arg APP=thirdparty -t onboarding-thirdparty .
	docker build --build-arg APP=worker -t onboarding-worker .

# Builds only; migrations are never run by this target.
docker-build-migration:
	docker build -f Dockerfile.migration -t onboarding-migration .

docker-run: docker-network
	docker run -d --name application --network onboarding-network --env-file .env.docker -p 8080:8080 onboarding-application
	docker run -d --name thirdparty --network onboarding-network --env-file .env.docker -p 8081:8081 onboarding-thirdparty
	docker run -d --name worker --network onboarding-network --env-file .env.docker onboarding-worker

docker-stop:
	docker rm -f worker thirdparty application
