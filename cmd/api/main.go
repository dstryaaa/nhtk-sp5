package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/config"
	"github.com/dstryaaa/nhtk-sp5/internal/httpapi"
	"github.com/dstryaaa/nhtk-sp5/internal/repo"
	"github.com/dstryaaa/nhtk-sp5/internal/service"
	"github.com/dstryaaa/nhtk-sp5/internal/worker"
)

func main() {
	if err := config.LoadDotEnv(".env"); err != nil {
		fmt.Println("dotenv:", err)
		os.Exit(1)
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Println("config:", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	r, err := repo.New(ctx, cfg.DSN)
	if err != nil {
		fmt.Println("repo:", err)
		os.Exit(1)
	}
	defer r.Close()

	svc := service.New(r)
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           httpapi.NewRouter(svc),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Workers: graceful shutdown через ctx. Start блокируется до завершения всех.
	wp := worker.New(r, cfg.Workers, cfg.Lease, cfg.PollInterval, 5*time.Second)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		wp.Start(ctx)
	}()

	// Reaper: возвращает в очередь задачи с истёкшим lease.
	wg.Add(1)
	go func() {
		defer wg.Done()
		worker.RunReaper(ctx, r, 10*time.Second)
	}()

	wg.Add(1)
	go func() { defer wg.Done(); worker.RunReaper(ctx, r, 10*time.Second) }()

	go func() {
		fmt.Printf("HTTP слушает :%d\n", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Println("listen:", err)
			stop()
		}
	}()

	<-ctx.Done()
	fmt.Println("получен сигнал остановки, graceful shutdown...")

	// 1. Перестаём принимать HTTP-запросы (текущие доигрывают).
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Println("http shutdown:", err)
	}

	// 2. Ждём workers: они завершат текущую задачу и выйдут по ctx.Done().
	wg.Wait()
	fmt.Println("остановлен")
}
