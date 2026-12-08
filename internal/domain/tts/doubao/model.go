package doubao

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	defaultDoubaoTTSModel   = "seed-tts-1.1"
	defaultDoubaoHTTPURL    = "https://openspeech.bytedance.com/api/v3/tts/unidirectional"
	defaultDoubaoWSURL      = "wss://openspeech.bytedance.com/api/v3/tts/unidirectional/stream"
	defaultDoubaoTTS3HTTP   = "https://voice.cn-beijing.volces.com/api/v3/text-to-speech/{voice_id}/streaming"
	defaultDoubaoTTS3WS     = "wss://voice.cn-beijing.volces.com/api/v3/text-to-speech/{voice_id}/streaming-input"
	defaultDoubaoAudioFmt   = "mp3"
	defaultDoubaoSampleHz   = 24000
	defaultDoubaoTTS3Bitbps = 64000
	resourceSeedTTS10       = "seed-tts-1.0"
	resourceSeedTTS20       = "seed-tts-2.0"
	resourceSeedICL10       = "seed-icl-1.0"
	resourceSeedICL20       = "seed-icl-2.0"
	modelSeedTTS11          = "seed-tts-1.1"
	modelSeedTTS20Standard  = "seed-tts-2.0-standard"
	modelSeedTTS20Expr      = "seed-tts-2.0-expressive"
	modelSeedTTS30          = "doubao-seed-tts-3.0"
	modelSeedICL10          = "seed-icl-1.0"
	modelSeedICL20Standard  = "seed-icl-2.0-standard"
	modelSeedICL20Expr      = "seed-icl-2.0-expressive"
)

type resolvedTTSModel struct {
	ConfigModel    string
	RequestModel   string
	ResourceID     string
	IsCloneVoice   bool
	IsV3API        bool
	VoiceFamily    string
	DerivedByVoice bool
}

func normalizeDoubaoTTSURL(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	return raw
}

func normalizeDoubaoModel(model string) string {
	model = strings.TrimSpace(strings.ToLower(model))
	switch model {
	case "", "default":
		return ""
	case strings.ToLower(modelSeedTTS11):
		return modelSeedTTS11
	case strings.ToLower(modelSeedTTS20Standard), "seed-tts-2.0":
		return modelSeedTTS20Standard
	case strings.ToLower(modelSeedTTS20Expr):
		return modelSeedTTS20Expr
	case strings.ToLower(modelSeedTTS30), "seed-tts-3.0", "seed-tts-3.0-standard":
		return modelSeedTTS30
	case strings.ToLower(modelSeedICL10):
		return modelSeedICL10
	case strings.ToLower(modelSeedICL20Standard):
		return modelSeedICL20Standard
	case strings.ToLower(modelSeedICL20Expr):
		return modelSeedICL20Expr
	default:
		return strings.TrimSpace(model)
	}
}

func isDoubaoTTS3Model(model string) bool {
	return normalizeDoubaoModel(model) == modelSeedTTS30
}

func inferDoubaoVoiceFamily(voice string) string {
	voice = strings.TrimSpace(strings.ToLower(voice))
	switch {
	case voice == "":
		return "unknown"
	case strings.Contains(voice, "_v3_uranus_bigtts"):
		return "tts3"
	case strings.HasPrefix(voice, "icl_uranus_"):
		return "tts2"
	case strings.HasPrefix(voice, "saturn_"):
		return "tts2"
	case strings.HasPrefix(voice, "s_"):
		return "icl1"
	case strings.HasPrefix(voice, "icl_"):
		return "icl1"
	case strings.Contains(voice, "_uranus_bigtts"):
		return "tts2"
	case strings.Contains(voice, "_bigtts"):
		return "tts1_bigtts"
	default:
		return "tts1"
	}
}

func isDoubaoCloneVoice(voice string) bool {
	switch inferDoubaoVoiceFamily(voice) {
	case "icl1", "icl2":
		return true
	default:
		return false
	}
}

func resolveDoubaoTTSModel(model, voice string) (resolvedTTSModel, error) {
	voiceFamily := inferDoubaoVoiceFamily(voice)
	isClone := voiceFamily == "icl1" || voiceFamily == "icl2"
	normalized := normalizeDoubaoModel(model)
	if voiceFamily == "tts3" && (normalized == "" || normalized == modelSeedTTS11 || normalized == modelSeedTTS20Standard || normalized == modelSeedTTS20Expr) {
		normalized = modelSeedTTS30
	}
	if voiceFamily == "tts2" && normalized == modelSeedTTS11 {
		normalized = modelSeedTTS20Standard
	}
	if voiceFamily == "tts1_bigtts" && (normalized == modelSeedTTS20Standard || normalized == modelSeedTTS20Expr) {
		normalized = modelSeedTTS11
	}
	if normalized == "" {
		switch voiceFamily {
		case "tts3":
			return resolvedTTSModel{
				ConfigModel:    modelSeedTTS30,
				RequestModel:   modelSeedTTS30,
				ResourceID:     "",
				IsCloneVoice:   false,
				IsV3API:        true,
				VoiceFamily:    voiceFamily,
				DerivedByVoice: true,
			}, nil
		case "icl2":
			return resolvedTTSModel{
				ConfigModel:    modelSeedICL20Expr,
				RequestModel:   modelSeedTTS20Expr,
				ResourceID:     resourceSeedICL20,
				IsCloneVoice:   true,
				VoiceFamily:    voiceFamily,
				DerivedByVoice: true,
			}, nil
		case "icl1":
			return resolvedTTSModel{
				ConfigModel:    modelSeedICL10,
				RequestModel:   "",
				ResourceID:     resourceSeedICL10,
				IsCloneVoice:   true,
				VoiceFamily:    voiceFamily,
				DerivedByVoice: true,
			}, nil
		case "tts2":
			return resolvedTTSModel{
				ConfigModel:    modelSeedTTS20Standard,
				RequestModel:   "",
				ResourceID:     resourceSeedTTS20,
				IsCloneVoice:   false,
				VoiceFamily:    voiceFamily,
				DerivedByVoice: true,
			}, nil
		default:
			return resolvedTTSModel{
				ConfigModel:    defaultDoubaoTTSModel,
				RequestModel:   modelSeedTTS11,
				ResourceID:     resourceSeedTTS10,
				IsCloneVoice:   false,
				VoiceFamily:    voiceFamily,
				DerivedByVoice: true,
			}, nil
		}
	}

	resolved := resolvedTTSModel{
		ConfigModel:  normalized,
		IsCloneVoice: isClone,
		VoiceFamily:  voiceFamily,
	}
	switch normalized {
	case modelSeedTTS11:
		if voiceFamily == "tts2" {
			resolved.RequestModel = ""
			resolved.ResourceID = resourceSeedTTS20
			break
		}
		resolved.RequestModel = modelSeedTTS11
		resolved.ResourceID = resourceSeedTTS10
	case modelSeedTTS20Standard:
		if voiceFamily == "tts2" {
			resolved.RequestModel = ""
		} else {
			resolved.RequestModel = modelSeedTTS20Standard
		}
		resolved.ResourceID = resourceSeedTTS20
	case modelSeedTTS20Expr:
		if voiceFamily == "tts2" {
			resolved.RequestModel = ""
		} else {
			resolved.RequestModel = modelSeedTTS20Expr
		}
		resolved.ResourceID = resourceSeedTTS20
	case modelSeedTTS30:
		resolved.RequestModel = modelSeedTTS30
		resolved.ResourceID = ""
		resolved.IsV3API = true
	case modelSeedICL10:
		resolved.RequestModel = ""
		resolved.ResourceID = resourceSeedICL10
	case modelSeedICL20Standard:
		resolved.RequestModel = modelSeedTTS20Standard
		resolved.ResourceID = resourceSeedICL20
	case modelSeedICL20Expr:
		resolved.RequestModel = modelSeedTTS20Expr
		resolved.ResourceID = resourceSeedICL20
	default:
		return resolvedTTSModel{}, fmt.Errorf("不支持的豆包 TTS 模型: %s", model)
	}

	if resolved.IsV3API {
		if voiceFamily == "tts1_bigtts" || voiceFamily == "tts2" {
			return resolvedTTSModel{}, fmt.Errorf("豆包语音合成大模型 3.0 仅支持 3.0 音色或 3.0 复刻音色，不支持 1.0/2.0 公版音色: %s", voice)
		}
		return resolved, nil
	}

	if voiceFamily == "icl1" && resolved.ResourceID != resourceSeedICL10 {
		return resolvedTTSModel{}, fmt.Errorf("豆包复刻 1.0 音色需要匹配 seed-icl-1.0 模型族")
	}
	if voiceFamily == "icl2" && resolved.ResourceID != resourceSeedICL20 {
		return resolvedTTSModel{}, fmt.Errorf("豆包复刻 2.0 音色需要匹配 seed-icl-2.0 模型族")
	}
	if (voiceFamily == "tts1" || voiceFamily == "tts1_bigtts" || voiceFamily == "tts2" || voiceFamily == "tts3") && strings.HasPrefix(resolved.ResourceID, "seed-icl-") {
		return resolvedTTSModel{}, fmt.Errorf("豆包公版音色不能使用 ICL 复刻模型族")
	}
	if voiceFamily == "tts1" && resolved.ResourceID == resourceSeedTTS20 {
		return resolvedTTSModel{}, fmt.Errorf("豆包 1.0 公版音色需要匹配 seed-tts-1.0 模型族")
	}

	return resolved, nil
}

func buildDoubaoTTS3Endpoint(rawURL, defaultTemplate, voiceID string, isWS bool) string {
	escapedVoice := url.PathEscape(strings.TrimSpace(voiceID))
	raw := strings.TrimSpace(rawURL)
	if raw == "" || isLegacyDoubaoUnidirectionalURL(raw) {
		return strings.ReplaceAll(defaultTemplate, "{voice_id}", escapedVoice)
	}
	if strings.Contains(raw, "{voice_id}") {
		return strings.ReplaceAll(raw, "{voice_id}", escapedVoice)
	}
	if strings.Contains(raw, "/api/v3/text-to-speech/") {
		return raw
	}
	if endpoint, ok := rewriteLegacyDoubaoTTS3Endpoint(raw, voiceID, isWS); ok {
		return endpoint
	}
	base := strings.TrimRight(raw, "/")
	if isWS {
		return base + "/api/v3/text-to-speech/" + escapedVoice + "/streaming-input"
	}
	return base + "/api/v3/text-to-speech/" + escapedVoice + "/streaming"
}

func isLegacyDoubaoUnidirectionalURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return lower == strings.ToLower(defaultDoubaoHTTPURL) ||
		lower == strings.ToLower(defaultDoubaoWSURL)
}

func rewriteLegacyDoubaoTTS3Endpoint(raw, voiceID string, isWS bool) (string, bool) {
	endpoint, err := url.Parse(raw)
	if err != nil || endpoint.Host == "" {
		return "", false
	}

	path := strings.TrimRight(endpoint.Path, "/")
	escapedPath := strings.TrimRight(endpoint.EscapedPath(), "/")
	for _, legacySuffix := range []string{"/api/v3/tts/unidirectional/stream", "/api/v3/tts/unidirectional"} {
		if !strings.HasSuffix(path, legacySuffix) {
			continue
		}
		newPath := strings.TrimSuffix(path, legacySuffix) + "/api/v3/text-to-speech/" + strings.TrimSpace(voiceID)
		newRawPath := strings.TrimSuffix(escapedPath, legacySuffix) + "/api/v3/text-to-speech/" + url.PathEscape(strings.TrimSpace(voiceID))
		if isWS {
			newPath += "/streaming-input"
			newRawPath += "/streaming-input"
		} else {
			newPath += "/streaming"
			newRawPath += "/streaming"
		}
		endpoint.Path = newPath
		endpoint.RawPath = newRawPath
		return endpoint.String(), true
	}
	return "", false
}

func normalizeDoubaoTTS3SampleRate(sampleRate int) int {
	switch sampleRate {
	case 8000, 16000, 22050, 24000, 32000, 44100, 48000:
		return sampleRate
	default:
		return defaultDoubaoSampleHz
	}
}
