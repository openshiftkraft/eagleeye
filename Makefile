CONTROLLER_GEN ?= $(shell go env GOPATH)/bin/controller-gen

.PHONY: all generate fixtures test build install-crds

all: generate fixtures test build

# deepcopy + CRDs from api/v1alpha1
generate:
	$(CONTROLLER_GEN) object paths=./api/...
	$(CONTROLLER_GEN) crd paths=./api/... output:crd:artifacts:config=config/crd

fixtures:
	python3 hack/gen-fixtures.py fixtures

test:
	go vet ./...
	go test ./...

build:
	go build -o bin/ ./cmd/...

install-crds:
	kubectl apply --server-side -f config/crd
