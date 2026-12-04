package reference

import "embed"

//go:embed *.html assets/*
var Static embed.FS
