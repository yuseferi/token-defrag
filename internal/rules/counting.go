package rules

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

const maxImageTokens = 12000

// toolInputJSON follows json.dumps(..., ensure_ascii=False) for values found in
// JSON transcripts. Python keeps a decimal point on integral floats and pads
// small exponents, while Go's shortest representation does not.
func toolInputJSON(block transcript.Block) string {
	var out strings.Builder
	writePythonJSON(&out, block["input"])
	return out.String()
}

func writePythonJSON(out *strings.Builder, value any) {
	switch value := value.(type) {
	case map[string]any:
		out.WriteByte('{')
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			keyJSON, _ := json.Marshal(key)
			out.Write(keyJSON)
			out.WriteByte(':')
			writePythonJSON(out, value[key])
		}
		out.WriteByte('}')
	case []any:
		out.WriteByte('[')
		for i, child := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			writePythonJSON(out, child)
		}
		out.WriteByte(']')
	case string:
		var encoded bytes.Buffer
		encoder := json.NewEncoder(&encoded)
		encoder.SetEscapeHTML(false)
		if encoder.Encode(value) == nil {
			out.WriteString(strings.TrimSuffix(encoded.String(), "\n"))
		}
	case float64:
		out.WriteString(pythonFloat(value))
	default:
		encoded, _ := json.Marshal(value)
		out.Write(encoded)
	}
}

func pythonFloat(value float64) string {
	if math.IsNaN(value) {
		return "NaN"
	}
	if math.IsInf(value, 1) {
		return "Infinity"
	}
	if math.IsInf(value, -1) {
		return "-Infinity"
	}
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if exponent := strings.LastIndexByte(text, 'e'); exponent >= 0 {
		mantissa, power := text[:exponent], text[exponent+1:]
		sign := ""
		if strings.HasPrefix(power, "+") || strings.HasPrefix(power, "-") {
			sign, power = power[:1], power[1:]
		}
		if len(power) < 2 {
			power = "0" + power
		}
		return mantissa + "e" + sign + power
	}
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

func resultTokens(block transcript.Block) int64 {
	content, ok := block["content"].([]any)
	if !ok {
		text, _ := resultText(block)
		return tokens(text)
	}
	var total int64
	for _, item := range content {
		inner, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if kind(inner) == "image" {
			total += imageTokens(inner)
		} else {
			total += tokens(stringField(inner, "text"))
		}
	}
	return total
}

// imageTokens ports Lightfoot's approximate API image cost. Base64 length is
// not a useful proxy: image cost is based on dimensions, capped at 12k tokens.
func imageTokens(block map[string]any) int64 {
	source, ok := block["source"].(map[string]any)
	if !ok || stringField(source, "type") != "base64" {
		return 1600
	}
	data := stringField(source, "data")
	chars := min(len(data), 87380) // at most 64 KiB after base64 decoding
	chars -= chars % 4
	raw, err := base64.StdEncoding.DecodeString(data[:chars])
	if err != nil {
		return 1600
	}
	width, height, ok := imageDimensions(raw)
	if !ok || width <= 0 || height <= 0 {
		return 1600
	}
	return max64(1, min64(maxImageTokens, int64(width)*int64(height)/750))
}

func imageDimensions(data []byte) (int, int, bool) {
	if len(data) >= 24 && bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")) {
		return int(binary.BigEndian.Uint32(data[16:20])), int(binary.BigEndian.Uint32(data[20:24])), true
	}
	if len(data) >= 10 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))) {
		return int(binary.LittleEndian.Uint16(data[6:8])), int(binary.LittleEndian.Uint16(data[8:10])), true
	}
	if len(data) >= 30 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		switch string(data[12:16]) {
		case "VP8 ":
			return int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff), int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff), true
		case "VP8L":
			if len(data) >= 25 {
				bits := uint32(data[21]) | uint32(data[22])<<8 | uint32(data[23])<<16 | uint32(data[24])<<24
				return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, true
			}
		case "VP8X":
			return int(uint32(data[24])|uint32(data[25])<<8|uint32(data[26])<<16) + 1,
				int(uint32(data[27])|uint32(data[28])<<8|uint32(data[29])<<16) + 1, true
		}
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xd8 {
		for i := 2; i+9 < len(data); {
			if data[i] != 0xff {
				i++
				continue
			}
			marker := data[i+1]
			if marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc {
				return int(binary.BigEndian.Uint16(data[i+7 : i+9])), int(binary.BigEndian.Uint16(data[i+5 : i+7])), true
			}
			length := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
			if length < 2 {
				return 0, 0, false
			}
			i += 2 + length
		}
	}
	return 0, 0, false
}
