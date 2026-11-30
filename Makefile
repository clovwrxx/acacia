BINARY := acacia
PREFIX  := /usr/local

.PHONY: all build clean install

all: build

build:
	go build -trimpath -ldflags="-s -w" -o $(BINARY) .

clean:
	rm -f $(BINARY)

install: build
	install -Dm755 $(BINARY) $(DESTDIR)$(PREFIX)/bin/$(BINARY)
