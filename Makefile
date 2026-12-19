.PHONY: build web test vet clean-help
build: web
	CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/desksearch ./cmd/desksearch
web:
	cd web && npm ci && npm run build
test:
	go test -count=1 ./...
vet:
	go vet ./...
