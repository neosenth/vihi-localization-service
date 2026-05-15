package locale

import "strings"

const Default = "en-IN"

type Definition struct {
	Code                string
	LanguageCode        string
	RegionCode          string
	GoogleSpeechCode    string
	GoogleTranslateCode string
	DisplayName         string
	NativeName          string
}

var Supported = []Definition{
	{Code: "en-IN", LanguageCode: "en", RegionCode: "IN", GoogleSpeechCode: "en-IN", GoogleTranslateCode: "en", DisplayName: "English", NativeName: "English"},
	{Code: "hi-IN", LanguageCode: "hi", RegionCode: "IN", GoogleSpeechCode: "hi-IN", GoogleTranslateCode: "hi", DisplayName: "Hindi", NativeName: "हिन्दी"},
	{Code: "ta-IN", LanguageCode: "ta", RegionCode: "IN", GoogleSpeechCode: "ta-IN", GoogleTranslateCode: "ta", DisplayName: "Tamil", NativeName: "தமிழ்"},
	{Code: "te-IN", LanguageCode: "te", RegionCode: "IN", GoogleSpeechCode: "te-IN", GoogleTranslateCode: "te", DisplayName: "Telugu", NativeName: "తెలుగు"},
	{Code: "bn-IN", LanguageCode: "bn", RegionCode: "IN", GoogleSpeechCode: "bn-IN", GoogleTranslateCode: "bn", DisplayName: "Bengali", NativeName: "বাংলা"},
	{Code: "or-IN", LanguageCode: "or", RegionCode: "IN", GoogleSpeechCode: "or-IN", GoogleTranslateCode: "or", DisplayName: "Odia", NativeName: "ଓଡ଼ିଆ"},
	{Code: "mr-IN", LanguageCode: "mr", RegionCode: "IN", GoogleSpeechCode: "mr-IN", GoogleTranslateCode: "mr", DisplayName: "Marathi", NativeName: "मराठी"},
	{Code: "gu-IN", LanguageCode: "gu", RegionCode: "IN", GoogleSpeechCode: "gu-IN", GoogleTranslateCode: "gu", DisplayName: "Gujarati", NativeName: "ગુજરાતી"},
	{Code: "kn-IN", LanguageCode: "kn", RegionCode: "IN", GoogleSpeechCode: "kn-IN", GoogleTranslateCode: "kn", DisplayName: "Kannada", NativeName: "ಕನ್ನಡ"},
	{Code: "ml-IN", LanguageCode: "ml", RegionCode: "IN", GoogleSpeechCode: "ml-IN", GoogleTranslateCode: "ml", DisplayName: "Malayalam", NativeName: "മലയാളം"},
}

var byCode = func() map[string]Definition {
	out := make(map[string]Definition, len(Supported)*2)
	for _, def := range Supported {
		out[strings.ToLower(def.Code)] = def
		out[def.LanguageCode] = def
	}
	return out
}()

func Normalize(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	key := strings.ToLower(strings.ReplaceAll(value, "_", "-"))
	if def, ok := byCode[key]; ok {
		return def.Code
	}
	if idx := strings.Index(key, "-"); idx > 0 {
		if def, ok := byCode[key[:idx]]; ok {
			return def.Code
		}
	}
	return fallback
}

func IsSupported(value string) bool {
	return Normalize(value, "") != ""
}

func SupportedCodes() []string {
	out := make([]string, 0, len(Supported))
	for _, def := range Supported {
		out = append(out, def.Code)
	}
	return out
}

func BaseLanguage(value string) string {
	code := Normalize(value, "")
	if code == "" {
		return ""
	}
	return strings.ToLower(strings.SplitN(code, "-", 2)[0])
}

func GoogleSpeechCode(value string) string {
	code := Normalize(value, Default)
	if def, ok := byCode[strings.ToLower(code)]; ok {
		return def.GoogleSpeechCode
	}
	return Default
}

func GoogleTranslateCode(value string) string {
	code := Normalize(value, Default)
	if def, ok := byCode[strings.ToLower(code)]; ok {
		return def.GoogleTranslateCode
	}
	return BaseLanguage(Default)
}
