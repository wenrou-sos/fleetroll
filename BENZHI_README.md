基于 Go 实现的物联网配置发布 Web 项目，一款控制平面服务，完成边缘设备注册、配置版本发布、分批部署、回滚与漂移审计。

# FleetRoll Evaluation Environment

FleetRoll is a Go and dependency-free frontend control plane for staged IoT configuration rollouts. The evaluation image retains the Go and Node.js toolchains so code can be edited, compiled, and tested inside the container.

## Build The Evaluation Image

```bash
./build_benzhi_docker.sh fleetroll-eval linux/amd64
./build_benzhi_docker.sh fleetroll-eval-arm64 linux/arm64
```

## Work Inside The Container

```bash
docker run -it fleetroll-eval:latest
```

## Standard Commands

```bash
go build ./...
go test ./... -count=1
go run ./cmd/fleetroll
npm --prefix frontend run build
```

The service listens on `127.0.0.1:8080` by default and stores its SQLite database under `./data`. No external database or C compiler is required.
