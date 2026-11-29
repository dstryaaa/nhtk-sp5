package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DSN          string        // postgres://...
	Port         int           // HTTP порт
	Workers      int           // число параллельных воркеров
	Lease        time.Duration // lease на выполнение задачи
	PollInterval time.Duration // пауза между попытками захвата
}

// LoadDotEnv читает файл .env и раскладывает переменные в окружение.
// Уже установленные переменные окружения НЕ перезаписываются.
// Вызываем один раз в main до Load().
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // .env опционален: в CI/docker переменные могут быть из окружения
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`) // срежем кавычки, если есть
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
	return sc.Err()
}

// Load читает настройки из переменных окружения.
// DSN обязателен, остальное — с разумными дефолтами.
func Load() (*Config, error) {
	cfg := &Config{
		DSN:          os.Getenv("DATABASE_URL"),
		Port:         8080,
		Workers:      2,
		Lease:        60 * time.Second,
		PollInterval: time.Second,
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("DATABASE_URL не задан")
	}
	if v := os.Getenv("HTTP_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("HTTP_PORT должен быть числом 1..65535")
		}
		cfg.Port = n
	}
	if v := os.Getenv("WORKERS_COUNT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("WORKERS_COUNT должен быть >= 1")
		}
		cfg.Workers = n
	}
	if v := os.Getenv("LEASE_DURATION"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("LEASE_DURATION: %w", err)
		}
		cfg.Lease = d
	}
	if v := os.Getenv("POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("POLL_INTERVAL: %w", err)
		}
		cfg.PollInterval = d
	}
	return cfg, nil
}
