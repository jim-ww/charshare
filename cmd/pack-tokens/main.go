// Command pack-tokens turns a .tiktoken vocabulary into the compact form in
// core/tokens: compressed, each token as a length byte followed by its bytes,
// in rank order.
//
//	go run ./cmd/pack-tokens cl100k_base.tiktoken > core/tokens/cl100k_base.gz
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/base64"
	"log"
	"os"
	"strconv"
	"strings"
)

func main() {
	in, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	out, _ := gzip.NewWriterLevel(os.Stdout, gzip.BestCompression)
	lines := bufio.NewScanner(in)
	for rank := 0; lines.Scan(); rank++ {
		encoded, number, _ := strings.Cut(lines.Text(), " ")
		token, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || number != strconv.Itoa(rank) || len(token) == 0 || len(token) > 255 {
			log.Fatalf("unexpected line %d: %q", rank+1, lines.Text())
		}
		out.Write([]byte{byte(len(token))})
		out.Write(token)
	}
	if err := lines.Err(); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
}
