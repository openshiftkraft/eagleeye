CONTROLLER_GEN ?= $(shell go env GOPATH)/bin/controller-gen

.PHONY: all generate test build install-crds dev

all: generate test build

# deepcopy + CRDs from api/v1alpha1 (also the chart's copy)
generate:
	$(CONTROLLER_GEN) object paths=./api/...
	$(CONTROLLER_GEN) crd paths=./api/... output:crd:artifacts:config=config/crd
	rm -f deploy/chart/eagleeye/crds/*.yaml && cp config/crd/*.yaml deploy/chart/eagleeye/crds/

test:
	go vet ./...
	go test ./...

build:
	go build -o bin/ ./cmd/...

install-crds:
	kubectl apply --server-side -f config/crd

dev:
	./hack/dev.sh
