build: tests cmds
all: lint tests cmds
tests: *.go */*.go */*/*.go
	go test -c -o ./bin/ -trimpath -ldflags '-w -s' ./...
cmds: *.go */*.go */*/*.go
	go build -o ./bin/ -trimpath -ldflags '-w -s' ./...
clean:
	rm -rf bin
lint:
	golangci-lint run
test:
	go test -v -failfast -parallel 10 -race -timeout 2m -short ./...
