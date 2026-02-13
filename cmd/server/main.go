package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/server"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
	"go.uber.org/zap"
)

func main() {
	// 加载配置
	cfg := config.Load()

	// 初始化日志
	loggerCfg := logger.Config{
		Level:        cfg.Log.Level,
		Format:       cfg.Log.Format,
		OutputPath:   cfg.Log.OutputPath,
		AlsoToStdout: cfg.Log.AlsoToStdout,
		EnableRotate: cfg.Log.OutputPath != "stdout" && cfg.Log.OutputPath != "",
		Rotate:       logger.DefaultConfig().Rotate,
		Sampling:     logger.DefaultConfig().Sampling,
	}
	logger.InitWithConfig(loggerCfg)
	defer logger.Sync()

	logger.Info("starting xiaozhi-server-go")

	// 创建服务器
	srv := server.New(cfg)

	// 优雅关闭
	done := make(chan bool, 1)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-quit
		logger.Info("received shutdown signal")

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := srv.Shutdown(ctx); err != nil {
			logger.Error("server shutdown error", zap.Error(err))
		}

		close(done)
	}()

	// 启动服务器

	if err := srv.Start(); err != nil {
		logger.Error("server error", zap.Error(err))
	}

	<-done
	logger.Info("server stopped")
}
