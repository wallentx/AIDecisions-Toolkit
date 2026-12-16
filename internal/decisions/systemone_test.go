package decisions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNativeSystemOneRoutes(t *testing.T) {
	for _, tc := range []struct {
		provider             Provider
		model, endpoint, env string
	}{
		{ProviderNVIDIA, "nvidia/nemotron-3.5-decision-8b", "https://integrate.api.nvidia.com/v1/systemone", "NVIDIA_API_KEY"},
		{ProviderSubQ, "subq-snap-1.3", "https://api.subq.ai/v1/systemone", "SUBQ_API_KEY"},
		{ProviderCeleris, "celeris-1.1-decision", "https://inference.celeris.ai/celeris-1-decision/v1/systemone", "CELERIS_API_KEY"},
		{ProviderFastino, "fastino/GLiDE", "https://api.fastino.ai/v1/systemone", "FASTINO_API_KEY"},
	} {
		t.Run(string(tc.provider), func(t *testing.T) {
			req := mixedCanonicalRequest()
			client := Client{Provider: tc.provider, Model: tc.model}
			preview, err := client.Preview(req)
			if err != nil || preview.Model != tc.model || preview.Endpoint != tc.endpoint || preview.Provider != tc.provider {
				t.Fatalf("unexpected route: %+v, %v", preview, err)
			}
			if _, err := client.Decide(t.Context(), req); err == nil || !strings.Contains(err.Error(), tc.env) {
				t.Fatalf("missing key error = %v, want %s", err, tc.env)
			}

			// Include the optional NVIDIA probability map. Other providers can
			// return only the scalar noul or also provide a confidence score.
			predicate := `"type":"noul","noul":0.92`
			score := `"score":1.1`
			switch tc.provider {
			case ProviderNVIDIA:
				predicate += `,"confidence":0.92,"probabilities":{"yes":0.92,"no":0.08}`
			case ProviderFastino:
				predicate += `,"confidence":0.92`
				score = `"score":1,"expected_level":1.1`
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/systemone" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				bearer, key := "Bearer example-key", ""
				if tc.provider == ProviderFastino {
					bearer, key = "", "example-key"
				}
				if r.Header.Get("Authorization") != bearer || r.Header.Get("X-API-Key") != key {
					t.Error("unexpected authentication headers")
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil || !bytes.Equal(raw, preview.Request) {
					t.Errorf("request differs from preview: %s, %v", raw, err)
				}
				var payload systemOneWireRequest
				if err := json.Unmarshal(raw, &payload); err != nil || payload.Model != tc.model || payload.State != req.Input ||
					len(payload.Questions) != 4 || payload.Questions["is_breaking"].Type != "noul" ||
					payload.Questions["department"].Type != "choice" || payload.Questions["severity"].Type != "score" {
					t.Errorf("unexpected request: %s, %v", raw, err)
				}
				fmt.Fprintf(w, `{"model":%q,"answers":{
					"is_breaking":{%s},
					"department":{"type":"choice","choice":"billing","probabilities":{"billing":0.95,"technical":0.03,"other":0.02},"confidence":0.93},
					"needs_human":{"type":"choice","choice":"true","probabilities":{"true":0.88,"false":0.12},"confidence":0.76},
					"severity":{"type":"score",%s,"probabilities":{"0":0.1,"1":0.7,"2":0.2},"confidence":0.5}
				},"usage":{"input_tokens":84,"output_tokens":4}}`, tc.model, predicate, score)
			}))
			defer srv.Close()
			client.APIKey = "example-key"
			client.Endpoint = srv.URL + "/v1/systemone"
			answers, err := client.Decide(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			assertMixedAnswers(t, answers, tc.provider, tc.model, tc.provider == ProviderNVIDIA || tc.provider == ProviderFastino, 1.1)
		})
	}
}

func TestNativeSystemOneLimits(t *testing.T) {
	for _, tc := range []struct {
		provider          Provider
		questions, levels int
	}{
		{ProviderNVIDIA, 512, 255},
		{ProviderSubQ, 256, 10},
		{ProviderCeleris, 512, 64},
		{ProviderFastino, 0, 255},
	} {
		t.Run(string(tc.provider), func(t *testing.T) {
			client := Client{Provider: tc.provider, Model: "test-model"}
			check := func(req Request, valid bool) {
				t.Helper()
				_, err := client.Preview(req)
				var unsupported *UnsupportedError
				if valid && err != nil {
					t.Fatalf("valid request rejected: %v", err)
				}
				if !valid && (!errors.As(err, &unsupported) || unsupported.Provider != tc.provider) {
					t.Fatalf("invalid request should yield provider limit error, got %v", err)
				}
			}
			if tc.questions > 0 {
				req := Request{Input: "evidence"}
				for i := 0; i < tc.questions; i++ {
					req.Questions = append(req.Questions, Question{Type: QuestionPredicate, Name: fmt.Sprintf("item%d", i), Instructions: "Check item."})
				}
				check(req, true)
				req.Questions = append(req.Questions, Question{Type: QuestionPredicate, Name: "extra", Instructions: "Check extra."})
				check(req, false)
			}
			req := Request{Input: "evidence", Questions: []Question{{Name: "score", Type: QuestionScore, Instructions: "Grade quality."}}}
			q := &req.Questions[0]
			for i := 0; i < tc.levels; i++ {
				q.Levels = append(q.Levels, ScoreLevel{Label: fmt.Sprint(i)})
			}
			check(req, true)
			if tc.levels < maxScoreLevels {
				q.Levels = append(q.Levels, ScoreLevel{Label: "extra"})
				check(req, false)
			}
			if tc.provider == ProviderSubQ {
				req.Questions = []Question{{Name: strings.Repeat("é", 100), Type: QuestionPredicate, Instructions: "Does it pass?"}}
				check(req, true)
				req.Questions[0].Name += "é"
				check(req, false)
			}
			if tc.provider == ProviderCeleris {
				req.Questions = []Question{{Name: "check", Type: QuestionPredicate, Instructions: "Does it pass?"}}
				req.Input = strings.Repeat("<", (8<<20)/6+1)
				check(req, false)
			}
		})
	}
}

func TestCelerisJSONValueLimit(t *testing.T) {
	choices := make([]ChoiceOption, 255)
	for i := range choices {
		choices[i].Value = StringChoice(fmt.Sprint(i))
	}
	// Four envelope values plus 386 questions of 259 values each leave
	// exactly 22 values for the three predicates and one four-level score.
	req := Request{Input: "evidence"}
	for i := 0; i < 386; i++ {
		req.Questions = append(req.Questions, Question{
			Name: fmt.Sprintf("choice%d", i), Type: QuestionChoice, Instructions: "Pick one.", Choices: choices,
		})
	}
	req.Questions = append(req.Questions,
		Question{Name: "plain", Type: QuestionPredicate, Instructions: "Valid?"},
		Question{Name: "one", Type: QuestionPredicate, Instructions: "Valid?", Criteria: &PredicateCriteria{TrueDescription: "Yes"}},
		Question{Name: "both", Type: QuestionPredicate, Instructions: "Valid?", Criteria: &PredicateCriteria{TrueDescription: "Yes", FalseDescription: "No"}},
		Question{Name: "score", Type: QuestionScore, Instructions: "Rate.", Levels: []ScoreLevel{{Label: "A"}, {Label: "B"}, {Label: "C"}, {Label: "D"}}},
	)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("oversized batch reached the network")
	}))
	defer srv.Close()
	client := Client{Provider: ProviderCeleris, Model: "celeris-1.1-decision", Endpoint: srv.URL, APIKey: "test"}
	if _, err := client.Preview(req); err != nil {
		t.Fatalf("100,000 values should fit: %v", err)
	}

	score := &req.Questions[len(req.Questions)-1]
	score.Levels = append(score.Levels, ScoreLevel{Label: "E"})
	check := func(err error) {
		t.Helper()
		var unsupported *UnsupportedError
		if !errors.As(err, &unsupported) || unsupported.Provider != ProviderCeleris || !strings.Contains(unsupported.Feature, "JSON values") {
			t.Fatalf("expected a Celeris value limit error for 100,001 values, got %v", err)
		}
	}
	_, err := client.Preview(req)
	check(err)
	_, err = client.Decide(t.Context(), req)
	check(err)
}

func TestFastinoRejectsMalformedScore(t *testing.T) {
	req := Request{Input: "case", Questions: []Question{{Name: "severity", Type: QuestionScore, Instructions: "How severe?", Levels: []ScoreLevel{{Label: "low"}, {Label: "high"}}}}}
	for _, fields := range []string{`"score":1`, `"score":1,"expected_level":1.5`, `"score":2,"expected_level":0.9`} {
		raw := []byte(`{"answers":{"severity":{"type":"score","probabilities":{"0":0.1,"1":0.9},"confidence":0.8,` + fields + `}}}`)
		_, err := decodeSystemOneWireResponse(ProviderFastino, "Fastino", req, nil, false, false, raw)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Kind != ErrProtocol {
			t.Fatalf("accepted invalid score %s, err=%v", fields, err)
		}
	}
}
