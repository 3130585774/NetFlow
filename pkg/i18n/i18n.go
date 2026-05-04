package i18n

import (
	"net/http"
	"os"
	"strings"
)

type Lang string

const (
	Auto Lang = "auto"
	EN   Lang = "en"
	ZH   Lang = "zh"
)

type T struct {
	lang Lang
}

func New(lang string) T {
	l := Detect(lang)
	return T{lang: l}
}

func Detect(prefer string) Lang {
	v := strings.ToLower(prefer)
	if strings.HasPrefix(v, "zh") {
		return ZH
	}
	if strings.HasPrefix(v, "en") {
		return EN
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v = strings.ToLower(os.Getenv(key))
		if strings.HasPrefix(v, "zh") || strings.Contains(v, "zh_cn") || strings.Contains(v, "zh_tw") {
			return ZH
		}
	}
	return EN
}

func FromRequest(r *http.Request) T {
	return New(r.Header.Get("Accept-Language"))
}

func (t T) Lang() Lang { return t.lang }

func (t T) Text(en, zh string) string {
	if t.lang == ZH {
		return zh
	}
	return en
}
