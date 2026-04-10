BINARY_NAME=backupsys
BINARY_WIN=$(BINARY_NAME).exe
BIN_DIR=bin

.PHONY: all build build-linux build-windows clean

all: build

build: build-linux build-windows

$(BIN_DIR):
	mkdir -p $(BIN_DIR)
	
build-linux: $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
	go build -ldflags="-s -w" \
	-o $(BIN_DIR)/$(BINARY_NAME) ./cmd/backup
	
build-windows: $(BIN_DIR)
	GOOS=windows GOARCH=amd64 \
	go build -ldflags="-s -w" \
	-o $(BIN_DIR)/$(BINARY_WIN) ./cmd/backup

clean:
	rm -f $(BIN_DIR)/$(BINARY_NAME) $(BIN_DIR)/$(BINARY_WIN)
