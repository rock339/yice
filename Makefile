.PHONY: admin build test

# 构建管理后台（React + Vite → internal/web/static，供 go:embed 内嵌）
admin:
	cd web/admin && npm ci && npm run build

# 兼容文档中的 build:admin 命名
build\:admin: admin

build: admin
	CGO_ENABLED=0 go build -o yice ./cmd/yice

test:
	go test ./... -count=1
