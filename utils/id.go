package utils

import gonanoid "github.com/matoous/go-nanoid/v2"

var defaultAlphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func NewID() string {
	// 62 ** 22 > 64 ** 21
	id, err := gonanoid.Generate(defaultAlphabet, 22)
	if err != nil {
		panic(err)
	}
	return id
}
