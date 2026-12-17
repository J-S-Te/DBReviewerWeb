#!/usr/bin/env bash
# 只在 GitHub 临时运行器中使用，预下载与安装共用同一份包和校验配置。
set -euo pipefail
: "${RUNNER_TEMP:?}"
case "${1:-}" in
  download) set -- --download-only ;;
  install) set -- ;;
  *) echo "文档工具操作无效" >&2; exit 2 ;;
esac

# 区域镜像偶发中断，保持使用 Ubuntu 官方归档站。
ubuntu_mirrors=/etc/apt/apt-mirrors.txt
if [[ -f "$ubuntu_mirrors" ]]; then
  printf '%s\n' 'https://archive.ubuntu.com/ubuntu/' | sudo tee "$ubuntu_mirrors" >/dev/null
fi
mkdir -p "$RUNNER_TEMP/ci-debs"
apt_options=(
  -o Acquire::Retries=1
  -o Acquire::http::Timeout=25
  -o Acquire::https::Timeout=25
  -o "Dir::Cache::archives=$RUNNER_TEMP/ci-debs"
)
sudo apt-get "${apt_options[@]}" update
sudo apt-get "${apt_options[@]}" install -y --no-install-recommends "$@" \
  fonts-noto-cjk libreoffice-writer poppler-utils poppler-data \
  tesseract-ocr tesseract-ocr-chi-sim tesseract-ocr-eng
