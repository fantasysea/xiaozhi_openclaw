.PHONY: build run test clean docker lint

# 变量
BINARY_NAME=xiaozhi-server
MAIN_PATH=./cmd/server
DOCKER_IMAGE=xiaozhi-server

# 构建
build:
	CGO_ENABLED=0 go build -o $(BINARY_NAME) $(MAIN_PATH)

# 运行
run:
	go run $(MAIN_PATH)

# 测试
test:
	go test -v ./...

# 覆盖率测试
coverage:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

# 代码检查
lint:
	golangci-lint run ./...

# 清理
clean:
	rm -f $(BINARY_NAME)
	rm -f coverage.out coverage.html

# Docker构建
docker-build:
	docker build -t $(DOCKER_IMAGE) .

# Docker运行
docker-run:
	docker run -p 8000:8000 --env-file .env $(DOCKER_IMAGE)

# Docker Compose
up:
	docker-compose up -d

down:
	docker-compose down

# 带Redis的分布式部署
up-distributed:
	docker-compose --profile distributed up -d

# 格式化代码
fmt:
	go fmt ./...

# 下载依赖
deps:
	go mod tidy
	go mod download

# 生成
generate:
	go generate ./...

# 帮助
help:
	@echo "可用命令:"
	@echo "  make build          - 构建二进制文件"
	@echo "  make run            - 运行服务"
	@echo "  make test           - 运行测试"
	@echo "  make coverage       - 生成测试覆盖率报告"
	@echo "  make lint           - 代码检查"
	@echo "  make clean          - 清理构建文件"
	@echo "  make docker-build   - 构建Docker镜像"
	@echo "  make docker-run     - 运行Docker容器"
	@echo "  make up             - Docker Compose启动"
	@echo "  make down           - Docker Compose停止"
	@echo "  make up-distributed - 启动分布式部署(含Redis)"
	@echo "  make deps           - 下载依赖"
