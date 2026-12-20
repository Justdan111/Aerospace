.PHONY: run serve test race vet fmt check check-app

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
