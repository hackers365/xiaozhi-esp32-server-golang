//go:build e2e

package nocgo_e2e

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"xiaozhi-esp32-server-golang/internal/codec/opus"
)

func connectMQTTDevice(t *testing.T, wsURL, mode string, rate int, readinessProbe ...bool) *device {
	t.Helper()
	id := fmt.Sprintf("nocgo-e2e-%s-%d", mode, time.Now().UnixNano())
	otaURL := strings.Replace(strings.TrimSuffix(wsURL, "/xiaozhi/v1/"), "ws://", "http://", 1) + "/xiaozhi/ota/"
	req, err := http.NewRequest(http.MethodPost, otaURL, bytes.NewBufferString("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Device-Id", id)
	req.Header.Set("Client-Id", "nocgo-e2e")
	response, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var ota struct {
		MQTT struct {
			Endpoint, Username, Password string
			ClientID                     string `json:"client_id"`
			PublishTopic                 string `json:"publish_topic"`
		} `json:"mqtt"`
	}
	if err = json.NewDecoder(response.Body).Decode(&ota); err != nil {
		t.Fatal(err)
	}
	if ota.MQTT.Endpoint == "" || ota.MQTT.PublishTopic == "" {
		t.Fatal("OTA did not supply MQTT credentials")
	}
	d := &device{events: make(chan deviceEvent, 2048), done: make(chan struct{}), rate: rate}
	type helloMessage struct {
		Type, State, Text string
		AudioParams       struct {
			SampleRate int `json:"sample_rate"`
		} `json:"audio_params"`
		UDP struct {
			Server, Key, Nonce string
			Port               int
		} `json:"udp"`
	}
	hellos := make(chan helloMessage, 4)
	opts := mqtt.NewClientOptions().AddBroker("tcp://" + ota.MQTT.Endpoint).SetClientID(ota.MQTT.ClientID).SetUsername(ota.MQTT.Username).SetPassword(ota.MQTT.Password).SetConnectTimeout(5 * time.Second)
	opts.SetDefaultPublishHandler(func(_ mqtt.Client, m mqtt.Message) {
		var event helloMessage
		if json.Unmarshal(m.Payload(), &event) != nil {
			return
		}
		if event.Type == "hello" {
			select {
			case hellos <- event:
			case <-d.done:
			}
			return
		}
		select {
		case d.events <- deviceEvent{typ: event.Type, state: event.State, text: event.Text, at: time.Now()}:
		case <-d.done:
		}
	})
	c := mqtt.NewClient(opts)
	if token := c.Connect(); !token.WaitTimeout(8*time.Second) || token.Error() != nil {
		t.Fatalf("MQTT connect: %v", token.Error())
	}
	t.Cleanup(func() { close(d.done); c.Disconnect(100) })
	d.writeJSON = func(value any) error {
		msg, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("expected JSON object")
		}
		msg["device_id"] = id
		data, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		token := c.Publish(ota.MQTT.PublishTopic, 0, false, data)
		if !token.WaitTimeout(5 * time.Second) {
			return fmt.Errorf("MQTT publish timeout")
		}
		return token.Error()
	}
	helloRequest := map[string]any{"type": "hello", "transport": "udp", "version": 3, "features": map[string]any{}, "audio_params": map[string]any{"sample_rate": rate, "channels": 1, "frame_duration": 20, "format": "opus"}}
	d.send(t, helloRequest)
	var hello helloMessage
	deadline := time.After(10 * time.Second)
	var retry <-chan time.Time
	if len(readinessProbe) > 0 && readinessProbe[0] {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		retry = ticker.C
	}
	for hello.Type == "" {
		select {
		case hello = <-hellos:
		case <-retry:
			d.send(t, helloRequest)
		case <-deadline:
			t.Fatal("MQTT hello timeout")
		}
	}
	key, err := hex.DecodeString(hello.UDP.Key)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := hex.DecodeString(hello.UDP.Nonce)
	if err != nil || len(nonce) != aes.BlockSize {
		t.Fatalf("UDP nonce: %v", err)
	}
	addr, err := net.ResolveUDPAddr("udp", fmt.Sprintf("%s:%d", hello.UDP.Server, hello.UDP.Port))
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close() })
	var sequence uint32
	d.writeAudio = func(audio []byte) error {
		sequence++
		packet := make([]byte, 16+len(audio))
		copy(packet, nonce)
		binary.BigEndian.PutUint16(packet[2:4], uint16(len(audio)))
		binary.BigEndian.PutUint32(packet[12:16], sequence)
		cipher.NewCTR(block, packet[:16]).XORKeyStream(packet[16:], audio)
		_, err := udp.Write(packet)
		return err
	}
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := udp.Read(buffer)
			if err != nil {
				return
			}
			if n <= 16 {
				continue
			}
			audio := make([]byte, n-16)
			cipher.NewCTR(block, buffer[:16]).XORKeyStream(audio, buffer[16:n])
			select {
			case d.events <- deviceEvent{audio: audio, at: time.Now()}:
			case <-d.done:
				return
			}
		}
	}()
	d.outputRate = hello.AudioParams.SampleRate
	d.decoder, err = opus.NewDecoder(d.outputRate, 1)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestNoCGOMQTTUDPVoiceRoundtrip(t *testing.T) {
	f := newCloudFixture(t)
	url := startServer(t, f, serverOptions{mqtt: true})
	for _, profile := range []struct {
		mode string
		rate int
	}{{"manual", 16000}, {"auto", 16000}, {"auto", 24000}} {
		t.Run(fmt.Sprintf("%s_%d", profile.mode, profile.rate), func(t *testing.T) {
			d := connectMQTTDevice(t, url, profile.mode, profile.rate)
			for turn := 0; turn < 2; turn++ {
				d.speak(t, profile.mode)
				d.roundtrip(t)
			}
		})
	}
	t.Logf("MQTT/UDP real process: pcm_bytes=%d cloud_vad_stops=%d llm=%d tts=%d", f.asrBytes.Load(), f.vadStops.Load(), f.llmCalls.Load(), f.ttsCalls.Load())
}
