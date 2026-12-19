.PHONY: run test race vet fmt check

run:
	cd backend && go run ./cmd/server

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
