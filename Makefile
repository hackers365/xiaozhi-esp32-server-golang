.DEFAULT_GOAL := build

GO ?= go
ifneq ($(origin OS),command line)
OS := $(shell $(GO) env GOOS)
endif
ARCH ?= $(shell $(GO) env GOARCH)

ifneq ($(filter help,$(MAKECMDGOALS)),help)
  ifeq ($(cgo_enable),0)
  else ifeq ($(cgo_enable),1)
  else
    $(error Specify cgo_enable=0 or cgo_enable=1)
  endif
endif

.PHONY: build release test help
build release test:
	$(GO) run ./scripts/build -action $@ -cgo=$(cgo_enable) -os=$(OS) -arch=$(ARCH)

help:
	@echo make build cgo_enable=0 OS=linux ARCH=arm64
	@echo make build cgo_enable=1
	@echo make release cgo_enable=0
	@echo make test cgo_enable=0
