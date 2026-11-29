package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
	"github.com/dstryaaa/nhtk-sp5/internal/repo"
)

// Ошибки уровня сервиса: HTTP-слой маппит их в коды.
var (
	ErrInvalidType    = errors.New("неизвестный тип задачи")
	ErrInvalidPayload = errors.New("некорректный payload")
	ErrNotFound       = repo.ErrNotFound
)

// AllowedTypes — белый список безопасных типов. Никакого exec/eval.
var AllowedTypes = map[string]func(json.RawMessage) error{
	"sum":           validateSum,
	"text_analysis": validateTextAnalysis,
}

type Service struct {
	repo *repo.Repo
}

func New(r *repo.Repo) *Service                   { return &Service{repo: r} }
func (s *Service) Ping(ctx context.Context) error { return s.repo.Ping(ctx) }

func (s *Service) Create(ctx context.Context, t *model.Task) error {
	validator, ok := AllowedTypes[t.Type]
	if !ok {
		return fmt.Errorf("%w: %q", ErrInvalidType, t.Type)
	}
	if len(t.Payload) == 0 {
		t.Payload = json.RawMessage(`{}`)
	}
	if !json.Valid(t.Payload) {
		return fmt.Errorf("%w: не JSON", ErrInvalidPayload)
	}
	if err := validator(t.Payload); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPayload, err)
	}

	// max_attempts: 0 → дефолт 3 (клиент не указал), вне 1..10 → 400.
	// Молчаливая подмена на 3 для невалидных значений — плохой UX.
	switch {
	case t.MaxAttempts == 0:
		t.MaxAttempts = 3
	case t.MaxAttempts < 1 || t.MaxAttempts > 10:
		return fmt.Errorf("%w: max_attempts должен быть 1..10", ErrInvalidPayload)
	}

	return s.repo.Create(ctx, t)
}

func (s *Service) Get(ctx context.Context, id string) (*model.Task, error) {
	return s.repo.GetByID(ctx, id)
}

type ListFilter struct {
	Status model.Status
	Limit  int
	Offset int
}

func (s *Service) List(ctx context.Context, f ListFilter) ([]*model.Task, int, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	return s.repo.List(ctx, f.Status, f.Limit, f.Offset)
}

// Cancel возвращает задачу при успехе (включая идемпотентный повтор).
func (s *Service) Cancel(ctx context.Context, id string) (*model.Task, error) {
	return s.repo.Cancel(ctx, id)
}

func validateSum(raw json.RawMessage) error {
	var p struct {
		Numbers []float64 `json:"numbers"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("ожидался {\"numbers\":[...]}: %v", err)
	}
	if len(p.Numbers) == 0 {
		return errors.New("numbers пустой")
	}
	if len(p.Numbers) > 1000 {
		return errors.New("слишком длинный массив (max 1000)")
	}
	return nil
}

func validateTextAnalysis(raw json.RawMessage) error {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("ожидался {\"text\":\"...\"}: %v", err)
	}
	if len(p.Text) == 0 {
		return errors.New("text пустой")
	}
	if len(p.Text) > 1_000_000 {
		return errors.New("текст слишком большой (max 1MB)")
	}
	return nil
}
