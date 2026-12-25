package aliyun_funasr

import (
	"reflect"
	"testing"

	"github.com/spf13/viper"
)

func TestConfigFromMapAcceptsLanguageHints(t *testing.T) {
	tests := []struct {
		name string
		cfg  map[string]interface{}
		want []string
	}{
		{
			name: "array value",
			cfg: map[string]interface{}{
				"language_hints": []interface{}{" zh ", "en", ""},
			},
			want: []string{"zh", "en"},
		},
		{
			name: "comma separated string value",
			cfg: map[string]interface{}{
				"language_hints": "zh,en",
			},
			want: []string{"zh", "en"},
		},
		{
			name: "language compatibility alias",
			cfg: map[string]interface{}{
				"language": "ja",
			},
			want: []string{"ja"},
		},
		{
			name: "nested aliyun_funasr config",
			cfg: map[string]interface{}{
				"aliyun_funasr": map[string]interface{}{
					"language_hints": []interface{}{"zh"},
				},
			},
			want: []string{"zh"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conf := ConfigFromMap(tt.cfg)
			if !reflect.DeepEqual(conf.LanguageHints, tt.want) {
				t.Fatalf("LanguageHints = %#v, want %#v", conf.LanguageHints, tt.want)
			}
		})
	}
}

func TestAutomaticEndConfig(t *testing.T) {
	viper.Set("asr.aliyun_funasr.auto_end", true)
	viper.Set("asr.aliyun_funasr.max_sentence_silence", 900)
	t.Cleanup(viper.Reset)
	conf := ConfigFromMap(nil)
	if !conf.AutoEnd || conf.MaxSentenceSilence != 900 {
		t.Fatalf("viper defaults: %+v", conf)
	}
	for _, silence := range []any{800, float64(800)} {
		conf = ConfigFromMap(map[string]any{"aliyun_funasr": map[string]any{"auto_end": false, "max_sentence_silence": silence}})
		if conf.AutoEnd || conf.MaxSentenceSilence != 800 {
			t.Fatalf("map override: %+v", conf)
		}
	}
	for _, silence := range []int{-1, 199, 6001} {
		conf := DefaultConfig()
		conf.MaxSentenceSilence = silence
		if _, err := NewAliyunFunASR(conf); err == nil {
			t.Fatalf("accepted invalid silence %d", silence)
		}
	}
}
