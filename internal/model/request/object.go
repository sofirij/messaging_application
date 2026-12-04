package request

type Upload struct {
	Filename     string `json:"filename"`
	DeclaredType string `json:"declared_type"`
	DeclaredSize int64  `json:"declared_size"`
	Purpose      string `json:"purpose"`
}
