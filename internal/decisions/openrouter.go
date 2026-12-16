package decisions

import (
	"context"
	"strings"
)

const (
	OpenRouterEndpoint    = "https://openrouter.ai/api/v1/decisions"
	openRouterDisplayName = "OpenRouter Decisions API"
)

type openRouterAdapter struct{}

// ResolveOpenRouterEndpoint validates an OpenRouter Decisions URL, defaulting to
// https://openrouter.ai/api/v1/decisions and normalizing bare hosts, /api, and
// /api/v1 base URLs. Explicit endpoint paths are preserved, and custom /v1 bases
// retain their /systemone gateway routing.
func ResolveOpenRouterEndpoint(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		trimmed = OpenRouterEndpoint
	}
	parsed, err := ValidateEndpoint(trimmed)
	if err != nil {
		return "", err
	}
	cleanEscaped := strings.TrimRight(parsed.EscapedPath(), "/")
	var targetEscaped string
	switch {
	case cleanEscaped == "":
		targetEscaped = "/api/v1/decisions"
	case cleanEscaped == "/api" || strings.HasSuffix(cleanEscaped, "/api"):
		targetEscaped = cleanEscaped + "/v1/decisions"
	case cleanEscaped == "/api/v1" || strings.HasSuffix(cleanEscaped, "/api/v1"):
		targetEscaped = cleanEscaped + "/decisions"
	case cleanEscaped == "/v1" || strings.HasSuffix(cleanEscaped, "/v1"):
		targetEscaped = cleanEscaped + "/systemone"
	default:
		targetEscaped = cleanEscaped
	}
	if err := setEscapedEndpointPath(parsed, targetEscaped); err != nil {
		return "", err
	}
	return parsed.String(), nil
}

func (a openRouterAdapter) preview(req Request, clientModel, endpoint string) (Preview, error) {
	model, err := requestModel(req, clientModel)
	if err != nil {
		return Preview{}, err
	}
	targetURL, err := ResolveOpenRouterEndpoint(endpoint)
	if err != nil {
		return Preview{}, err
	}
	body, _, err := encodeSystemOneWireRequest(ProviderOpenRouter, model, req, 0, maxScoreLevels)
	if err != nil {
		return Preview{}, err
	}
	return Preview{
		Provider: ProviderOpenRouter,
		Endpoint: targetURL,
		Model:    model,
		Request:  body,
	}, nil
}

func (a openRouterAdapter) decide(ctx context.Context, c Client, req Request) (Response, error) {
	model, err := requestModel(req, c.Model)
	if err != nil {
		return Response{}, err
	}
	targetURL, err := ResolveOpenRouterEndpoint(c.Endpoint)
	if err != nil {
		return Response{}, err
	}
	body, choiceMaps, err := encodeSystemOneWireRequest(ProviderOpenRouter, model, req, 0, maxScoreLevels)
	if err != nil {
		return Response{}, err
	}
	if err := ValidateAPIKey(c.APIKey, ProviderOpenRouter); err != nil {
		return Response{}, err
	}
	headers := map[string]string{"Authorization": "Bearer " + c.APIKey}
	respBytes, err := postJSON(ctx, ProviderOpenRouter, openRouterDisplayName, targetURL, headers, body, c.HTTP, nil)
	if err != nil {
		return Response{}, err
	}
	return decodeSystemOneWireResponse(ProviderOpenRouter, openRouterDisplayName, req, choiceMaps, false, true, respBytes)
}
