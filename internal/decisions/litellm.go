package decisions

import (
	"context"
	"errors"
	"strings"
)

const (
	liteLLMDisplayName  = "LiteLLM Decisions API"
	liteLLMMaxQuestions = 128
)

type liteLLMAdapter struct{}

// ResolveLiteLLMEndpoint validates a configured LiteLLM URL and normalizes base URLs
// onto /v1/decisions while preserving explicit /v1/decisions, /decisions, or /v1/systemone paths.
func ResolveLiteLLMEndpoint(rawURL string) (endpoint string, systemOne bool, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false, errors.New("litellm requires an explicit endpoint URL (set --endpoint or configure providers.litellm.endpoint)")
	}
	parsed, err := ValidateEndpoint(trimmed)
	if err != nil {
		return "", false, err
	}
	cleanEscaped := strings.TrimRight(parsed.EscapedPath(), "/")
	var targetEscaped string
	switch {
	case cleanEscaped == "":
		targetEscaped = "/v1/decisions"
	case cleanEscaped == "/v1" || strings.HasSuffix(cleanEscaped, "/v1"):
		targetEscaped = cleanEscaped + "/decisions"
	case cleanEscaped == "/systemone" || strings.HasSuffix(cleanEscaped, "/systemone"):
		targetEscaped = cleanEscaped
		systemOne = true
	default:
		targetEscaped = cleanEscaped
	}
	if err := setEscapedEndpointPath(parsed, targetEscaped); err != nil {
		return "", false, err
	}
	return parsed.String(), systemOne, nil
}

func (a liteLLMAdapter) preview(req Request, clientModel, endpoint string) (Preview, error) {
	model, err := requestModel(req, clientModel)
	if err != nil {
		return Preview{}, err
	}
	targetURL, systemOne, err := ResolveLiteLLMEndpoint(endpoint)
	if err != nil {
		return Preview{}, err
	}
	var body []byte
	if systemOne {
		body, _, err = encodeSystemOneWireRequest(ProviderLiteLLM, model, req, liteLLMMaxQuestions, typeSafeMaxScoreLevels)
	} else {
		body, err = encodeOpenAIWireRequest(ProviderLiteLLM, model, req, liteLLMMaxQuestions, true)
	}
	if err != nil {
		return Preview{}, err
	}
	return Preview{
		Provider: ProviderLiteLLM,
		Endpoint: targetURL,
		Model:    model,
		Request:  body,
	}, nil
}

func (a liteLLMAdapter) decide(ctx context.Context, c Client, req Request) (Response, error) {
	model, err := requestModel(req, c.Model)
	if err != nil {
		return Response{}, err
	}
	targetURL, systemOne, err := ResolveLiteLLMEndpoint(c.Endpoint)
	if err != nil {
		return Response{}, err
	}
	var (
		body       []byte
		choiceMaps map[string]map[string]ChoiceValue
	)
	if systemOne {
		body, choiceMaps, err = encodeSystemOneWireRequest(ProviderLiteLLM, model, req, liteLLMMaxQuestions, typeSafeMaxScoreLevels)
	} else {
		body, err = encodeOpenAIWireRequest(ProviderLiteLLM, model, req, liteLLMMaxQuestions, true)
	}
	if err != nil {
		return Response{}, err
	}
	if err := ValidateAPIKey(c.APIKey, ProviderLiteLLM); err != nil {
		return Response{}, err
	}
	headers := map[string]string{"Authorization": "Bearer " + c.APIKey}
	respBytes, err := postJSON(ctx, ProviderLiteLLM, liteLLMDisplayName, targetURL, headers, body, c.HTTP, nil)
	if err != nil {
		return Response{}, err
	}
	if systemOne {
		return decodeSystemOneWireResponse(ProviderLiteLLM, liteLLMDisplayName, req, choiceMaps, false, true, respBytes)
	}
	return decodeOpenAIWireResponse(ProviderLiteLLM, liteLLMDisplayName, req, respBytes)
}
