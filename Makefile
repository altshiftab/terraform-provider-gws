HOSTNAME  := app.terraform.io
NAMESPACE := altshift
NAME      := gws
BINARY    := terraform-provider-$(NAME)
VERSION   := 0.1.0
OS_ARCH   := $(shell go env GOOS)_$(shell go env GOARCH)

INSTALL_DIR := $(HOME)/.terraform.d/plugins/$(HOSTNAME)/$(NAMESPACE)/$(NAME)/$(VERSION)/$(OS_ARCH)

.PHONY: build install uninstall test testacc fmt vet tidy clean guard-release-versions

build:
	go build -o $(BINARY)

install: build
	mkdir -p $(INSTALL_DIR)
	mv $(BINARY) $(INSTALL_DIR)/$(BINARY)

uninstall:
	rm -rf $(INSTALL_DIR)

test:
	go test ./... -v -timeout=120s

testacc:
	TF_ACC=1 go test ./... -v -timeout=120m

fmt:
	go fmt ./...

vet:
	go vet ./...

tidy:
	go mod tidy

clean:
	rm -f $(BINARY)

# A release must not be built from a test version (a pseudo-version) of my modules: the published
# provider runs every production apply. goreleaser runs this before it builds anything.
guard-release-versions:
	@modules=$$(GOWORK=off go list -m -f '{{with .Replace}}{{.Path}} {{.Version}}{{else}}{{.Path}} {{.Version}}{{end}}' all) && \
	test_versions=$$(printf '%s\n' "$$modules" | grep -E '^github\.com/(Motmedel|altshiftab|vphpersson|intilgroup)/[^ ]* v[^ ]*[0-9]{14}-[0-9a-f]{12}$$' || true) && \
	if [ -n "$$test_versions" ]; then printf '[release] Built from test versions of my modules; release them first:\n%s\n' "$$test_versions" >&2; exit 1; fi
