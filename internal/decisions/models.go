package decisions

// ModelPresets offers offline suggestions for the text Decisions API. A
// deployment can also use its own model ID, including a LiteLLM alias.
func ModelPresets(p Provider) []string {
	const nemotron = "nvidia/nemotron-3.5-decision-8b"
	switch p {
	case ProviderOpenAI:
		return []string{"gpt-6-luna"}
	case ProviderTypeSafe:
		return []string{"jev-latest"}
	case ProviderNVIDIA:
		return []string{nemotron}
	case ProviderSubQ:
		return []string{"subq-snap-1.3"}
	case ProviderCeleris:
		return []string{"celeris-1.1-decision"}
	case ProviderFastino:
		return []string{"fastino/GLiDE"}
	case ProviderGemini:
		return []string{"gemini-decision-2", "gemini-decision-1"}
	case ProviderOpenRouter:
		// The request takes the catalog ID, which can differ from the dated
		// model page slug. See /api/v1/models?output_modalities=decisions.
		return []string{
			"~typesafe/jev-latest",
			"google/gemini-decision-2",
			nemotron,
			nemotron + ":free",
			"baseten/bison-1",
			"baseten/elephant-1",
			"cloudflare/clef",
			"cloudflare/clef-omni",
			"google/gemini-decision-1",
			"liquid/d1.2",
			"liquid/d1.3-ultra",
			"microsoft/microsoft-decision-1.1",
			"nace-ai/drex-max-v2",
			"openai/gpt-6-luna-decisions",
			"perplexity/pplx-decider-v1.3:free",
			"perplexity/pplx-decider-flash-v1.3:free",
			"typesafe/jev-1.14",
		}
	default:
		return nil
	}
}
