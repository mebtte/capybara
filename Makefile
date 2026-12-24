.PHONY: build dnsrelay web test dev dev-wifi deploy-dev ssh logs copy-password

# 开发部署始终构建开发版, 包括带发布标签的提交和与 build 一起执行的情况.
ifneq ($(filter deploy-dev,$(MAKECMDGOALS)),)
override VITE_CAPYBARA_VERSION :=
web_build_args := -- --mode utm
else ifndef VITE_CAPYBARA_VERSION
# 发布流程传入触发构建的标签. 本地构建选取当前提交上最高的 x.y.z 标签.
VITE_CAPYBARA_VERSION := $(shell git tag --points-at HEAD --sort=-version:refname 2>/dev/null | grep -E '^[0-9]+[.][0-9]+[.][0-9]+$$' | head -n 1)
endif
export VITE_CAPYBARA_VERSION

platform := linux-arm64
bin := build/$(platform)/capybara
archive := build/capybara-$(if $(VITE_CAPYBARA_VERSION),$(VITE_CAPYBARA_VERSION)-)$(platform).tar.gz
config := $(HOME)/Library/Application Support/Capybara/OpenWrt
guest := ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o IdentityAgent=none -o StrictHostKeyChecking=yes -o 'UserKnownHostsFile="$(config)/known_hosts"' -o GlobalKnownHostsFile=/dev/null -i "$(config)/id_ed25519" -p 2222 root@127.0.0.1

# 发布包名包含版本标签和平台, 开发包名仅包含平台. 解压后直接得到 capybara.
build: web dnsrelay
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.version=$$VITE_CAPYBARA_VERSION -X main.upgradeFrom=$$CAPYBARA_UPGRADE_FROM" -o $(bin) .
	# OpenWrt 以 root 解压时会恢复归档属主. 同时固定名称和数字 ID, 与 procd 服务账号一致.
	chmod 0755 $(bin)
	COPYFILE_DISABLE=1 tar --owner=root:0 --group=root:0 -czf "$(archive)" -C $(dir $(bin)) capybara
	test "$$(tar -tzf "$(archive)")" = capybara
	CAPYBARA_BUILD_DIR="$(CURDIR)/build" go test ./internal/update -run '^TestBuildPackage$$' -count=1

# 转发器随主程序内嵌, 安装后由 OpenWrt 作为独立进程运行.
dnsrelay:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o internal/proxy/assets/dnsrelay ./internal/proxy/dnsrelay/cmd

web: web/node_modules/.package-lock.json
	npm --prefix web run build $(web_build_args)

web/node_modules/.package-lock.json: web/package-lock.json web/package.json
	npm --prefix web ci

test: web dnsrelay
	npm --prefix web test
	go test -race ./...
	go vet ./...
	sh deploy/test.sh

dev: web/node_modules/.package-lock.json
	npm --prefix web run dev

dev-wifi: web/node_modules/.package-lock.json
	npm --prefix web run dev -- --mode wifi

deploy-dev: build
	sh deploy/install.sh $(bin)

ssh:
	$(guest)

logs:
	$(guest) 'logread -f -e capybara'

# 仅读取 UTM 初次安装时生成的本地凭据.
copy-password:
	@test -s "$(config)/root-password.txt"
	@tr -d '\r\n' < "$(config)/root-password.txt" | pbcopy
