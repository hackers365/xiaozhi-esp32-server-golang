package configprovider

import "testing"

func TestNormalizeProviderInfersKnownProviderInsteadOfConfigID(t *testing.T) {
	tests := []struct {
		name       string
		configType string
		configID   string
		data       map[string]interface{}
		want       string
	}{
		{
			name:       "llm openai compatible proxy id",
			configType: "llm",
			configID:   "proxy_qwen",
			data: map[string]interface{}{
				"type":     "openai",
				"base_url": "https://api.onethingai.com/v1",
			},
			want: "openai",
		},
		{
			name:       "asr tencent custom id with appid and secret_id",
			configType: "asr",
			configID:   "cloud_cn_asr",
			data: map[string]interface{}{
				"appid":      "123456",
				"secret_id":  "sid",
				"secret_key": "skey",
			},
			want: "tencent",
		},
		{
			name:       "asr tencent inferred from engine_model_type",
			configType: "asr",
			configID:   "custom_asr",
			data: map[string]interface{}{
				"appid":             123456,
				"engine_model_type": "16k_zh",
			},
			want: "tencent",
		},
		{
			name:       "asr xunfei custom id with appid and api_secret",
			configType: "asr",
			configID:   "xf_asr",
			data: map[string]interface{}{
				"appid":      "xf123",
				"api_secret": "xfsecret",
			},
			want: "xunfei",
		},
		{
			name:       "asr funasr custom id",
			configType: "asr",
			configID:   "local_asr",
			data: map[string]interface{}{
				"host": "127.0.0.1",
				"port": 10096,
			},
			want: "funasr",
		},
		{
			name:       "tts aliyun qwen custom id",
			configType: "tts",
			configID:   "proxy_tts",
			data: map[string]interface{}{
				"api_url": "https://dashscope.aliyuncs.com/api/v1/services/aigc/multimodal-generation/generation",
				"model":   "qwen-tts",
			},
			want: "aliyun_qwen",
		},
		{
			name:       "unknown vad falls back to managed default",
			configType: "vad",
			configID:   "custom_vad",
			data:       map[string]interface{}{},
			want:       "ten_vad",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeProvider(tt.configType, tt.configID, tt.data); got != tt.want {
				t.Fatalf("NormalizeProvider() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExportDataAddsNormalizedProviderAndLLMType(t *testing.T) {
	got := ExportData("llm", "proxy_qwen", "proxy_qwen", map[string]interface{}{
		"model_name": "qwen-plus",
	})

	if got["provider"] != "openai" {
		t.Fatalf("provider = %q, want openai", got["provider"])
	}
	if got["type"] != "openai" {
		t.Fatalf("type = %q, want openai", got["type"])
	}
}
