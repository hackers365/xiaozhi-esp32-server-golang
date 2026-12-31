// Decode a single raw Opus packet into a 24 kHz mono PCM16LE file.
package main

import (
	"encoding/binary"
	"log"
	"os"

	"xiaozhi-esp32-server-golang/internal/codec/opus"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("用法: test_opus <opus文件> [raw]")
	}
	packet, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	const rate = 24000
	d, err := opus.NewDecoder(rate, 1)
	if err != nil {
		log.Fatal(err)
	}
	pcm := make([]int16, rate*120/1000)
	n, err := d.Decode(packet, pcm)
	if err != nil {
		log.Fatal(err)
	}
	data, err := binary.Append(nil, binary.LittleEndian, pcm[:n])
	if err != nil {
		log.Fatal(err)
	}
	path := os.Args[1] + ".pcm"
	if err = os.WriteFile(path, data, 0644); err != nil {
		log.Fatal(err)
	}
	log.Printf("已将 %d 个 PCM 样本写入 %s", n, path)
}
