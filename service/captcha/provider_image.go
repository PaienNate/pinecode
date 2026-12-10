package captcha

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math/big"
	"math/rand"
	"strings"
	"time"

	gonanoid "github.com/matoous/go-nanoid/v2"
)

// ImageProvider 图片验证码提供者
type ImageProvider struct {
	store  Store
	config *Config
}

// NewImageProvider 创建图片验证码提供者
func NewImageProvider(store Store, config *Config) *ImageProvider {
	return &ImageProvider{store: store, config: config}
}

// Name 返回提供者名称
func (p *ImageProvider) Name() string {
	return "image"
}

// Generate 生成验证码
func (p *ImageProvider) Generate(ctx context.Context) (*CaptchaResult, *CaptchaData, error) {
	length := p.config.Length
	if length <= 0 {
		length = 4
	}
	text := generateRandomText(length)

	id, err := gonanoid.New(16)
	if err != nil {
		return nil, nil, err
	}

	width := p.config.Width
	height := p.config.Height
	if width <= 0 {
		width = 240
	}
	if height <= 0 {
		height = 80
	}

	img := generateCaptchaImage(text, width, height)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, nil, err
	}

	data := base64.StdEncoding.EncodeToString(buf.Bytes())

	expireSeconds := p.config.ExpireSeconds
	if expireSeconds <= 0 {
		expireSeconds = 300
	}

	now := time.Now()
	captchaData := &CaptchaData{
		ID:        id,
		Answer:    strings.ToLower(text),
		CreatedAt: now,
		ExpiresAt: now.Add(time.Duration(expireSeconds) * time.Second),
	}

	result := &CaptchaResult{
		ID:          id,
		ContentType: "image/png",
		Data:        data,
	}

	return result, captchaData, nil
}

// Verify 验证验证码
func (p *ImageProvider) Verify(ctx context.Context, id, answer string) bool {
	data, err := p.store.Get(ctx, id)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(answer), data.Answer)
}

// 字符集 - 去除容易混淆的字符
var charset = []rune("23456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz")

func generateRandomText(length int) string {
	text := make([]rune, length)
	limit := big.NewInt(int64(len(charset)))
	for i := range text {
		n, err := crand.Int(crand.Reader, limit)
		if err != nil {
			panic("captcha: crypto/rand failed: " + err.Error())
		}
		text[i] = charset[n.Int64()]
	}
	return string(text)
}

func generateCaptchaImage(text string, width, height int) image.Image {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	img := image.NewRGBA(image.Rect(0, 0, width, height))

	bgColors := []color.RGBA{
		{245, 245, 245, 255}, {255, 250, 240, 255}, {240, 248, 255, 255},
		{245, 255, 250, 255}, {255, 245, 238, 255},
	}
	bgColor := bgColors[rng.Intn(len(bgColors))]

	for y := range height {
		for x := range width {
			img.Set(x, y, bgColor)
		}
	}

	textColors := []color.RGBA{
		{60, 60, 60, 255}, {80, 40, 40, 255}, {40, 80, 40, 255},
		{40, 40, 80, 255}, {100, 50, 50, 255},
	}

	// 干扰线
	for range 5 {
		lineColor := color.RGBA{
			uint8(rng.Intn(100) + 100), uint8(rng.Intn(100) + 100),
			uint8(rng.Intn(100) + 100), 255,
		}
		drawLine(img, rng, width, height, lineColor)
	}

	// 干扰点
	for range width * height / 20 {
		x := rng.Intn(width)
		y := rng.Intn(height)
		dotColor := color.RGBA{
			uint8(rng.Intn(150) + 50), uint8(rng.Intn(150) + 50),
			uint8(rng.Intn(150) + 50), 255,
		}
		img.Set(x, y, dotColor)
	}

	// 绘制文字
	charWidth := width / (len(text) + 1)
	charHeight := height * 2 / 3

	for i, char := range text {
		textColor := textColors[rng.Intn(len(textColors))]
		x := charWidth/2 + i*charWidth + rng.Intn(10) - 5
		y := (height-charHeight)/2 + rng.Intn(10) - 5
		drawChar(img, rng, string(char), x, y, charWidth, charHeight, textColor)
	}

	return img
}

func drawLine(img *image.RGBA, rng *rand.Rand, width, height int, c color.Color) {
	x1 := rng.Intn(width)
	y1 := rng.Intn(height)
	x2 := rng.Intn(width)
	y2 := rng.Intn(height)

	dx := abs(x2 - x1)
	dy := abs(y2 - y1)
	sx, sy := 1, 1
	if x1 > x2 {
		sx = -1
	}
	if y1 > y2 {
		sy = -1
	}
	err := dx - dy

	for {
		img.Set(x1, y1, c)
		if x1 == x2 && y1 == y2 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x1 += sx
		}
		if e2 < dx {
			err += dx
			y1 += sy
		}
	}
}

var charPatterns = map[rune][]string{
	'2': {"#####", "....#", "#####", "#....", "#####"},
	'3': {"#####", "....#", "#####", "....#", "#####"},
	'4': {"#...#", "#...#", "#####", "....#", "....#"},
	'5': {"#####", "#....", "#####", "....#", "#####"},
	'6': {"#####", "#....", "#####", "#...#", "#####"},
	'7': {"#####", "....#", "....#", "....#", "....#"},
	'8': {"#####", "#...#", "#####", "#...#", "#####"},
	'9': {"#####", "#...#", "#####", "....#", "#####"},
	'A': {".###.", "#...#", "#####", "#...#", "#...#"},
	'B': {"####.", "#...#", "####.", "#...#", "####."},
	'C': {".####", "#....", "#....", "#....", ".####"},
	'D': {"####.", "#...#", "#...#", "#...#", "####."},
	'E': {"#####", "#....", "####.", "#....", "#####"},
	'F': {"#####", "#....", "####.", "#....", "#...."},
	'G': {".####", "#....", "#.###", "#...#", ".####"},
	'H': {"#...#", "#...#", "#####", "#...#", "#...#"},
	'J': {"....#", "....#", "....#", "#...#", ".###."},
	'K': {"#...#", "#..#.", "###..", "#..#.", "#...#"},
	'L': {"#....", "#....", "#....", "#....", "#####"},
	'M': {"#...#", "##.##", "#.#.#", "#...#", "#...#"},
	'N': {"#...#", "##..#", "#.#.#", "#..##", "#...#"},
	'P': {"####.", "#...#", "####.", "#....", "#...."},
	'Q': {".###.", "#...#", "#.#.#", "#..#.", ".##.#"},
	'R': {"####.", "#...#", "####.", "#..#.", "#...#"},
	'S': {".####", "#....", ".###.", "....#", "####."},
	'T': {"#####", "..#..", "..#..", "..#..", "..#.."},
	'U': {"#...#", "#...#", "#...#", "#...#", ".###."},
	'V': {"#...#", "#...#", "#...#", ".#.#.", "..#.."},
	'W': {"#...#", "#...#", "#.#.#", "##.##", "#...#"},
	'X': {"#...#", ".#.#.", "..#..", ".#.#.", "#...#"},
	'Y': {"#...#", ".#.#.", "..#..", "..#..", "..#.."},
	'Z': {"#####", "...#.", "..#..", ".#...", "#####"},
	'a': {".....", ".####", "#...#", "#...#", ".####"},
	'b': {"#....", "####.", "#...#", "#...#", "####."},
	'c': {".....", ".####", "#....", "#....", ".####"},
	'd': {"....#", ".####", "#...#", "#...#", ".####"},
	'e': {".###.", "#...#", "#####", "#....", ".####"},
	'f': {"..##.", ".#...", "####.", ".#...", ".#..."},
	'g': {".####", "#...#", ".####", "....#", ".###."},
	'h': {"#....", "####.", "#...#", "#...#", "#...#"},
	'j': {"..#..", ".....", "..#..", "..#..", ".#..."},
	'k': {"#....", "#..#.", "###..", "#..#.", "#...#"},
	'm': {".....", "##.#.", "#.#.#", "#...#", "#...#"},
	'n': {".....", "####.", "#...#", "#...#", "#...#"},
	'p': {"####.", "#...#", "####.", "#....", "#...."},
	'q': {".####", "#...#", ".####", "....#", "....#"},
	'r': {".....", ".###.", "#....", "#....", "#...."},
	's': {".####", "#....", ".###.", "....#", "####."},
	't': {".#...", "####.", ".#...", ".#...", "..##."},
	'u': {".....", "#...#", "#...#", "#...#", ".####"},
	'v': {".....", "#...#", "#...#", ".#.#.", "..#.."},
	'w': {".....", "#...#", "#.#.#", "#.#.#", ".#.#."},
	'x': {".....", "#...#", ".#.#.", ".#.#.", "#...#"},
	'y': {"#...#", "#...#", ".####", "....#", ".###."},
	'z': {".....", "#####", "..#..", ".#...", "#####"},
}

func drawChar(img *image.RGBA, rng *rand.Rand, char string, x, y, maxWidth, maxHeight int, c color.Color) {
	r := []rune(char)[0]
	pattern, ok := charPatterns[r]
	if !ok {
		for dy := range maxHeight {
			for dx := range maxWidth / 2 {
				img.Set(x+dx, y+dy, c)
			}
		}
		return
	}

	patternHeight := len(pattern)
	patternWidth := len(pattern[0])

	scaleX := maxWidth / patternWidth
	scaleY := maxHeight / patternHeight
	if scaleX < 2 {
		scaleX = 2
	}
	if scaleY < 2 {
		scaleY = 2
	}

	for py, row := range pattern {
		for px, pixel := range row {
			if pixel == '#' {
				for sy := range scaleY {
					for sx := range scaleX {
						px2 := x + px*scaleX + sx
						py2 := y + py*scaleY + sy
						img.Set(px2, py2, c)
					}
				}
			}
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
