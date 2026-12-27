// Package languages lists the languages that a character can speak.
package languages

// Language has an ISO 639-1 code.
type Language struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// All is sorted by how common they are among people who like roleplay chats.
var All = []Language{
	{"en", "English"},
	{"es", "Spanish"},
	{"pt", "Portuguese"},
	{"fr", "French"},
	{"de", "German"},
	{"it", "Italian"},
	{"ru", "Russian"},
	{"ja", "Japanese"},
	{"ko", "Korean"},
	{"zh", "Chinese"},
	{"ar", "Arabic"},
	{"hi", "Hindi"},
	{"id", "Indonesian"},
	{"tr", "Turkish"},
	{"pl", "Polish"},
	{"nl", "Dutch"},
	{"sv", "Swedish"},
	{"vi", "Vietnamese"},
	{"th", "Thai"},
	{"uk", "Ukrainian"},
}

// Name returns the code itself if it's unknown.
func Name(code string) string {
	for _, l := range All {
		if l.Code == code {
			return l.Name
		}
	}
	return code
}
