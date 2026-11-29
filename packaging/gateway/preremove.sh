#!/bin/sh
set -e

# 卸载前停服务。网关无状态，不需要迁移或清理任何数据。
if command -v systemctl >/dev/null 2>&1; then
    systemctl stop cofellow-gateway >/dev/null 2>&1 || true
    systemctl disable cofellow-gateway >/dev/null 2>&1 || true
fi

exit 0
