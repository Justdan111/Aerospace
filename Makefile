.PHONY: run serve test race vet fmt check check-app fuzz loadtest chaos

run:
	cd backend && go run ./cmd/server

# Like run, but always from the same file, so that the macOS firewall asks about
# incoming connections once and not every time. Use this for testing with a phone.
serve:
	cd backend && go build -o bin/server ./cmd/server && ./bin/server

test:
	cd backend && go test -count=1 ./...

race:
	cd backend && go test -race -count=1 ./...

vet:
	cd backend && go vet ./...

# Fails if any file needs formatting.
fmt:
	@cd backend && files=$$(gofmt -l .) && if [ -n "$$files" ]; then echo "needs gofmt: $$files"; exit 1; fi

check: fmt vet race

check-app:
	cd mobile && npx tsc --noEmit && npx expo lint && npx jest

# About five minutes: one minute for each target.
fuzz:
	cd backend && \
	go test -run '^$$' -fuzz '^FuzzValidate$$' -fuzztime 60s ./internal/telemetry && \
	go test -run '^$$' -fuzz '^FuzzFromWire$$' -fuzztime 60s ./internal/telemetry && \
	go test -run '^$$' -fuzz '^FuzzClientMessage$$' -fuzztime 60s ./internal/api && \
	go test -run '^$$' -fuzz '^FuzzPolygon$$' -fuzztime 60s ./internal/fence && \
	go test -run '^$$' -fuzz '^FuzzStarIsRefused$$' -fuzztime 60s ./internal/fence

# Against a server that is already running.
loadtest:
	cd backend && go run ./cmd/loadtest

# The app's connection code against a real server that is killed and restarted.
chaos:
	cd mobile && npm run chaos
