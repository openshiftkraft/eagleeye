CONTROLLER_GEN ?= $(shell go env GOPATH)/bin/controller-gen

.PHONY: all generate test build install-crds dev

all: generate test build

# deepcopy + CRDs from api/v1alpha1
generate:
	$(CONTROLLER_GEN) object paths=./api/...
	$(CONTROLLER_GEN) crd paths=./api/... output:crd:artifacts:config=config/crd

test:
	go vet ./...
	go test ./...

build:
	go build -o bin/ ./cmd/...

install-crds:
	kubectl apply --server-side -f config/crd

dev:
	./hack/dev.sh
