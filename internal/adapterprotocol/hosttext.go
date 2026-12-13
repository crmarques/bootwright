package adapterprotocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type TextBound interface {
	MaxBytes() int
	Unicode() bool
}

type DefaultBound struct{}

func (DefaultBound) MaxBytes() int { return maxDetail }
func (DefaultBound) Unicode() bool { return false }

type ValueBound struct{}

func (ValueBound) MaxBytes() int { return 200 }
func (ValueBound) Unicode() bool { return false }

type NativeCoordinateBound struct{}

func (NativeCoordinateBound) MaxBytes() int { return MaxNativeCoordinate }
func (NativeCoordinateBound) Unicode() bool { return true }

type NativeCauseBound struct{}

func (NativeCauseBound) MaxBytes() int { return MaxNativeCause }
func (NativeCauseBound) Unicode() bool { return true }

type Text = HostText[DefaultBound]

type HostText[B TextBound] struct {
	text     string
	withheld int
}

var withheldText = regexp.MustCompile(`^<withheld: ([1-9][0-9]{0,8}) bytes>$`)

var errHostTextNotString = errors.New("host text is not a JSON string")

func NewText(value string) Text { return NewHostText[DefaultBound](value) }

func NewHostText[B TextBound](value string) HostText[B] {
	var bound B
	if matched := withheldText.FindStringSubmatch(value); matched != nil {
		length, _ := strconv.Atoi(matched[1])
		return HostText[B]{withheld: length}
	}
	if !keptHostText(value, bound) {
		return HostText[B]{withheld: max(len(value), 1)}
	}
	return HostText[B]{text: value}
}

func keptHostText(value string, bound TextBound) bool {
	if len(value) > bound.MaxBytes() || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if !unicode.IsPrint(r) || !bound.Unicode() && r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

func (h HostText[B]) Text() (string, bool) { return h.text, h.withheld == 0 }

func (h HostText[B]) Withheld() bool { return h.withheld != 0 }

func (h HostText[B]) Empty() bool { return h.text == "" && h.withheld == 0 }

func (h HostText[B]) Equal(expected string) bool { return h.withheld == 0 && h.text == expected }

func (h HostText[B]) Render() string {
	if h.withheld != 0 {
		return "<withheld: " + strconv.Itoa(h.withheld) + " bytes>"
	}
	return h.text
}

func (h HostText[B]) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(h.Render()); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

func (h *HostText[B]) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '"' {
		return errHostTextNotString
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if !utf8.Valid(data) || !pairedEscapes(data) {
		*h = HostText[B]{withheld: max(len(value), 1)}
		return nil
	}
	*h = NewHostText[B](value)
	return nil
}

func (HostText[B]) hostText() {}

func IsHostText(value any) bool {
	_, is := value.(interface{ hostText() })
	return is
}

func (h HostText[B]) trimmedEmpty() bool { return strings.TrimSpace(h.text) == "" && h.withheld == 0 }

func pairedEscapes(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if i+1 >= len(raw) {
			return false
		}
		if raw[i+1] != 'u' {
			i++
			continue
		}
		if i+6 > len(raw) {
			return false
		}
		code, err := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		if err != nil || code >= 0xdc00 && code <= 0xdfff {
			return false
		}
		if code >= 0xd800 && code <= 0xdbff {
			if i+12 > len(raw) || raw[i+6] != '\\' || raw[i+7] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+8:i+12]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
		i += 5
	}
	return true
}
