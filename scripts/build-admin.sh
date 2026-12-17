#!/usr/bin/env bash
# 构建管理后台：React + Vite 产物写入 internal/web/static，供 Go go:embed 内嵌。
set -euo pipefail
cd "$(dirname "$0")/../web/admin"
npm ci
npm run build
