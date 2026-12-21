package manager

import "testing"

func TestVADTestSampleCountUsesSileroWindow(t *testing.T) {
	got := vadTestSampleCount("custom_vad", map[string]interface{}{
		"provider":    "silero_vad",
		"sample_rate": 16000,
	})
	if got != 512 {
		t.Fatalf("vadTestSampleCount() = %d, want 512", got)
	}
}

func TestVADTestSampleCountUsesSilero8KWindow(t *testing.T) {
	got := vadTestSampleCount("custom_vad", map[string]interface{}{
		"provider":    "silero_vad",
		"sample_rate": 8000,
	})
	if got != 256 {
		t.Fatalf("vadTestSampleCount() = %d, want 256", got)
	}
}

func TestVADTestSampleCountUsesTenHopSize(t *testing.T) {
	got := vadTestSampleCount("custom_vad", map[string]interface{}{
		"provider": "ten_vad",
		"hop_size": 320,
	})
	if got != 320 {
		t.Fatalf("vadTestSampleCount() = %d, want 320", got)
	}
}

func TestRedactSensitiveCoversTencentAndXunfeiSecrets(t *testing.T) {
	input := map[string]interface{}{
		"asr": map[string]interface{}{
			"tencent": map[string]interface{}{
				"appid":      "123456",
				"secret_id":  "sid",
				"secret_key": "super-secret-key",
			},
			"xunfei": map[string]interface{}{
				"api_key":    "xf-key",
				"api_secret": "xf-secret",
			},
		},
	}

	got := redactSensitive(input)
	asrMap := got["asr"].(map[string]interface{})
	tencentMap := asrMap["tencent"].(map[string]interface{})
	if tencentMap["secret_key"] != "***" {
		t.Fatalf("secret_key = %v, want ***", tencentMap["secret_key"])
	}
	if tencentMap["appid"] != "123456" {
		t.Fatalf("appid = %v, want 123456", tencentMap["appid"])
	}
	xunfeiMap := asrMap["xunfei"].(map[string]interface{})
	if xunfeiMap["api_secret"] != "***" || xunfeiMap["api_key"] != "***" {
		t.Fatalf("xunfei secrets not redacted: %+v", xunfeiMap)
	}
}
