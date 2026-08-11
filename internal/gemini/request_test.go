package gemini

import "testing"

func TestInspectRequest_selects_official_token_tier_when_supported_model_requests_size(t *testing.T) {
	tests := []struct {
		name      string
		modelPath string
		imageSize string
		want      int64
	}{
		{"stable 512", "gemini-3.1-flash-image", "512", imageTokens512},
		{"stable 1K", "gemini-3.1-flash-image", "1K", imageTokens1K},
		{"stable 2K", "gemini-3.1-flash-image", "2K", imageTokens2K},
		{"stable 4K", "gemini-3.1-flash-image", "4K", imageTokens4K},
		{"preview 0.5K", "gemini-3.1-flash-image-preview", "0.5K", imageTokens512},
		{"provider-prefixed stable", "providers/google/models/gemini-3.1-flash-image", "2K", imageTokens2K},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Given
			path := "/v1beta/models/" + test.modelPath + ":generateContent"
			body := []byte(`{"generationConfig":{"imageConfig":{"imageSize":"` + test.imageSize + `"}}}`)

			// When
			metadata, ok := InspectRequest(path, body)

			// Then
			if !ok {
				t.Fatal("expected a supported native Gemini request")
			}
			if metadata.perImageTokens != test.want {
				t.Fatalf("per-image tokens = %d, want %d", metadata.perImageTokens, test.want)
			}
		})
	}
}

func TestInspectRequest_accepts_snake_case_image_config_and_defaults_supported_models_to_1K(t *testing.T) {
	// Given
	snakeCaseBody := []byte(`{"generation_config":{"image_config":{"image_size":"4K"}}}`)
	defaultBody := []byte(`{"contents":[]}`)

	// When
	snakeCase, snakeCaseOK := InspectRequest(
		"/v1beta/models/gemini-3.1-flash-image-preview:streamGenerateContent", snakeCaseBody,
	)
	defaultSize, defaultOK := InspectRequest("/v1beta/models/gemini-3.1-flash-image:generateContent", defaultBody)

	// Then
	if !snakeCaseOK || snakeCase.perImageTokens != imageTokens4K {
		t.Fatalf("snake case metadata = %#v, ok = %t", snakeCase, snakeCaseOK)
	}
	if !defaultOK || defaultSize.perImageTokens != imageTokens1K {
		t.Fatalf("default metadata = %#v, ok = %t", defaultSize, defaultOK)
	}
}

func TestInspectRequest_rejects_unrelated_models_and_malformed_json(t *testing.T) {
	tests := []struct {
		name string
		path string
		body []byte
	}{
		{"other Gemini model", "/v1beta/models/gemini-2.5-flash:generateContent", []byte(`{}`)},
		{"other provider", "/v1beta/models/imagen-4.0-generate-001:generateContent", []byte(`{}`)},
		{"wrong action", "/v1beta/models/gemini-3.1-flash-image:countTokens", []byte(`{}`)},
		{"malformed request", "/v1beta/models/gemini-3.1-flash-image:generateContent", []byte(`{`)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// When
			_, ok := InspectRequest(test.path, test.body)

			// Then
			if ok {
				t.Fatal("expected request to pass through without augmentation")
			}
		})
	}
}

func TestInspectRequest_reads_mixed_image_config_field_forms(t *testing.T) {
	// Given
	body := []byte(`{"generationConfig":{"imageConfig":{"imageSize":""},"image_config":{"image_size":"4K"}}}`)

	// When
	metadata, ok := InspectRequest("/v1beta/models/gemini-3.1-flash-image:generateContent", body)

	// Then
	if !ok || metadata.PerImageTokens() != imageTokens4K {
		t.Fatalf("metadata = %#v, ok = %t", metadata, ok)
	}
}

func TestNativeModelFromPath_accepts_only_exact_native_model_routes(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"direct model", "/v1beta/models/gemini-3.1-flash-image:generateContent", true},
		{"provider-prefixed model", "/v1beta/models/providers/google/models/gemini-3.1-flash-image:streamGenerateContent", true},
		{"unrelated route", "/v1beta/arbitrary/models/gemini-3.1-flash-image:generateContent", false},
		{"uppercase model", "/v1beta/models/GEMINI-3.1-FLASH-IMAGE:generateContent", false},
		{"trailing slash", "/v1beta/models/gemini-3.1-flash-image/:generateContent", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Given
			path := test.path

			// When
			model, _, ok := nativeModelFromPath(path)
			ok = ok && isSupportedModel(model)

			// Then
			if ok != test.want {
				t.Fatalf("match = %t, want %t", ok, test.want)
			}
		})
	}
}
