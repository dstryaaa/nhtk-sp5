package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Ошибки: temporary → retry, permanent → сразу Failed (в текущей схеме Fail всегда
// делает retry до max_attempts; permanent можно добавить позже через отдельный метод).
var ErrPermanent = errors.New("permanent error")

// Handler выполняет задачу и возвращает result (JSON) или ошибку.
type Handler func(payload json.RawMessage) (json.RawMessage, error)

// Handlers — реестр безопасных типов. Никакого exec/eval.
var Handlers = map[string]Handler{
	"sum":           handleSum,
	"text_analysis": handleTextAnalysis,
}

func handleSum(payload json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Numbers []float64 `json:"numbers"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPermanent, err)
	}
	if len(p.Numbers) == 0 {
		return nil, fmt.Errorf("%w: numbers пустой", ErrPermanent)
	}
	var sum float64
	for _, n := range p.Numbers {
		sum += n
	}
	out, _ := json.Marshal(map[string]float64{"sum": sum})
	return out, nil
}

func handleTextAnalysis(payload json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPermanent, err)
	}
	if p.Text == "" {
		return nil, fmt.Errorf("%w: text пустой", ErrPermanent)
	}
	chars := utf8.RuneCountInString(p.Text)
	words := len(strings.Fields(p.Text))
	uniq := map[string]struct{}{}
	for _, w := range strings.Fields(strings.ToLower(p.Text)) {
		uniq[w] = struct{}{}
	}
	out, _ := json.Marshal(map[string]int{
		"chars": chars, "words": words, "unique_words": len(uniq),
	})
	return out, nil
}
