.PHONY: build test test-db run web

build:
	go build -o flagstone ./cmd/flagstone

test:
	go test ./logbuf ./provider ./security ./solver -count=1

test-db:
	@test -n "$$FLAGSTONE_TEST_DSN" || (echo "set FLAGSTONE_TEST_DSN to a disposable flagstone_test_* database" && exit 1)
	go test ./... -count=1

run: build
	./flagstone

web:
	cd web && NEXT_EXPORT=1 next build --webpack && rm -rf ../webui/dist && cp -R out ../webui/dist
