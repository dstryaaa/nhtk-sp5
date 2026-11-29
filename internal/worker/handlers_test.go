package worker

import (
	"encoding/json"
	"testing"
)

func TestHandleSum(t *testing.T) {
	out, err := handleSum(json.RawMessage(`{"numbers":[1,2,3.5]}`))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Sum float64 `json:"sum"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatal(err)
	}
	if r.Sum != 6.5 {
		t.Fatalf("want 6.5, got %v", r.Sum)
	}
}

func TestHandleSumEmpty(t *testing.T) {
	if _, err := handleSum(json.RawMessage(`{"numbers":[]}`)); err == nil {
		t.Fatal("want error for empty numbers")
	}
}

func TestHandleSumInvalidJSON(t *testing.T) {
	if _, err := handleSum(json.RawMessage(`{oops`)); err == nil {
		t.Fatal("want error for invalid json")
	}
}

func TestHandleTextAnalysis(t *testing.T) {
	out, err := handleTextAnalysis(json.RawMessage(`{"text":"hello world hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]int
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m["words"] != 3 {
		t.Fatalf("want words=3, got %d (%+v)", m["words"], m)
	}
	if m["unique_words"] != 2 {
		t.Fatalf("want unique_words=2, got %d (%+v)", m["unique_words"], m)
	}
	if m["chars"] != 17 {
		t.Fatalf("want chars=17, got %d (%+v)", m["chars"], m)
	}
}

func TestHandleTextAnalysisEmpty(t *testing.T) {
	if _, err := handleTextAnalysis(json.RawMessage(`{"text":""}`)); err == nil {
		t.Fatal("want error for empty text")
	}
}
