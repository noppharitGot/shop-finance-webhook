package linehook

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	_ "image/png"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/user/shop-finance-manager/internal/receiptocr"
)

type OCRClient interface {
	ExtractText(ctx context.Context, imagePath string) (string, error)
}

type TesseractOCR struct {
	Command string
	Lang    string
	Timeout time.Duration
}

type ocrImageVariant struct {
	Label   string
	Path    string
	Cleanup func()
}

type scoredOCRText struct {
	Text  string
	Score int
}

func (o TesseractOCR) ExtractText(ctx context.Context, imagePath string) (string, error) {
	command := strings.TrimSpace(o.Command)
	if command == "" {
		command = "tesseract"
	}

	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 25 * time.Second
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var texts []string
	var errors []string

	variants, err := buildOCRVariants(imagePath)
	if err != nil {
		errors = append(errors, err.Error())
	}
	for _, variant := range variants {
		if variant.Cleanup != nil {
			defer variant.Cleanup()
		}

		psms := []int{4}
		switch variant.Label {
		case "original":
			psms = []int{3, 4, 6}
		case "full-binary":
			psms = []int{4, 6}
		default:
			psms = []int{6, 11}
		}

		for _, psm := range psms {
			text, runErr := o.runTesseract(runCtx, command, variant.Path, psm)
			if runErr != nil {
				errors = append(errors, fmt.Sprintf("%s: %s", variant.Label, runErr.Error()))
				continue
			}
			texts = append(texts, text)
		}
	}

	best := chooseBestOCRText(texts)
	if strings.TrimSpace(best) != "" {
		return best, nil
	}

	return "", fmt.Errorf("ocr failed: %s", strings.Join(errors, " | "))
}

func (o TesseractOCR) runTesseract(ctx context.Context, command, imagePath string, psm int) (string, error) {
	args := []string{imagePath, "stdout"}
	if lang := strings.TrimSpace(o.Lang); lang != "" {
		args = append(args, "-l", lang)
	}
	if psm > 0 {
		args = append(args, "--psm", fmt.Sprintf("%d", psm))
	}

	cmd := exec.CommandContext(ctx, command, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("run %s psm=%d: %w (%s)", command, psm, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func buildOCRVariants(imagePath string) ([]ocrImageVariant, error) {
	source, err := os.Open(imagePath)
	if err != nil {
		return nil, fmt.Errorf("open image: %w", err)
	}
	defer source.Close()

	img, _, err := image.Decode(source)
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}

	bounds := img.Bounds()
	headerRect := image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Max.X, bounds.Min.Y+int(float64(bounds.Dy())*0.42))
	metaRect := image.Rect(bounds.Min.X+int(float64(bounds.Dx())*0.45), bounds.Min.Y+int(float64(bounds.Dy())*0.10), bounds.Max.X, bounds.Min.Y+int(float64(bounds.Dy())*0.42))
	totalsRect := image.Rect(bounds.Min.X+int(float64(bounds.Dx())*0.44), bounds.Min.Y+int(float64(bounds.Dy())*0.60), bounds.Max.X, bounds.Min.Y+int(float64(bounds.Dy())*0.92))

	variants := []ocrImageVariant{
		{Label: "original", Path: imagePath},
	}

	if variant, variantErr := writeProcessedVariant(img, bounds, 4, 230, false, "receipt-ocr-full-gray-*.png"); variantErr == nil {
		variant.Label = "full-gray"
		variants = append(variants, variant)
	}
	if variant, variantErr := writeProcessedVariant(img, bounds, 4, 188, true, "receipt-ocr-full-binary-*.png"); variantErr == nil {
		variant.Label = "full-binary"
		variants = append(variants, variant)
	}
	if variant, variantErr := writeProcessedVariant(img, headerRect, 5, 225, false, "receipt-ocr-header-*.png"); variantErr == nil {
		variant.Label = "header"
		variants = append(variants, variant)
	}
	if variant, variantErr := writeProcessedVariant(img, metaRect, 6, 180, true, "receipt-ocr-meta-*.png"); variantErr == nil {
		variant.Label = "meta"
		variants = append(variants, variant)
	}
	if variant, variantErr := writeProcessedVariant(img, totalsRect, 7, 170, true, "receipt-ocr-totals-*.png"); variantErr == nil {
		variant.Label = "totals"
		variants = append(variants, variant)
	}

	return variants, nil
}

func writeProcessedVariant(img image.Image, rect image.Rectangle, scale int, threshold uint8, binary bool, pattern string) (ocrImageVariant, error) {
	rect = rect.Intersect(img.Bounds())
	if rect.Empty() {
		return ocrImageVariant{}, fmt.Errorf("empty image rect")
	}
	if scale <= 0 {
		scale = 1
	}

	dst := image.NewGray(image.Rect(0, 0, rect.Dx()*scale, rect.Dy()*scale))
	for y := 0; y < dst.Bounds().Dy(); y++ {
		for x := 0; x < dst.Bounds().Dx(); x++ {
			srcX := rect.Min.X + x/scale
			srcY := rect.Min.Y + y/scale
			gray := color.GrayModel.Convert(img.At(srcX, srcY)).(color.Gray)
			gray.Y = enhanceGray(gray.Y, threshold, binary)
			dst.SetGray(x, y, gray)
		}
	}

	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return ocrImageVariant{}, fmt.Errorf("create temp image: %w", err)
	}
	defer file.Close()

	if err := png.Encode(file, dst); err != nil {
		_ = os.Remove(file.Name())
		return ocrImageVariant{}, fmt.Errorf("encode temp image: %w", err)
	}

	return ocrImageVariant{
		Path:    file.Name(),
		Cleanup: func() { _ = os.Remove(file.Name()) },
	}, nil
}

func enhanceGray(value uint8, threshold uint8, binary bool) uint8 {
	if binary {
		if value > threshold {
			return 255
		}
		return 0
	}

	const low = 24
	const high = 235
	if value <= low {
		return 0
	}
	if value >= high {
		return 255
	}
	return uint8((int(value) - low) * 255 / (high - low))
}

func chooseBestOCRText(candidates []string) string {
	seen := make(map[string]struct{})
	scored := make([]scoredOCRText, 0, len(candidates))
	bestText := ""
	bestScore := -1

	for _, candidate := range candidates {
		cleaned := strings.TrimSpace(candidate)
		if cleaned == "" {
			continue
		}
		key := compactOCRText(cleaned)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}

		score := scoreOCRText(cleaned)
		scored = append(scored, scoredOCRText{Text: cleaned, Score: score})
		if score > bestScore {
			bestScore = score
			bestText = cleaned
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].Score > scored[j].Score
	})

	limit := 4
	if len(scored) < limit {
		limit = len(scored)
	}
	if limit > 1 {
		merged := mergeOCRTexts(scored[:limit])
		if mergedScore := scoreOCRText(merged); mergedScore > bestScore {
			return merged
		}
	}
	return bestText
}

func scoreOCRText(text string) int {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0
	}

	score := len(strings.Fields(trimmed))
	extracted := receiptocr.ExtractFields(trimmed)
	if extracted.Title != "" {
		score += 40
	}
	if extracted.VendorName != "" {
		score += 30
	}
	if extracted.Amount != nil {
		score += 80
	}
	if extracted.ReceiptAt != nil {
		score += 60
	}
	if compact := compactOCRText(trimmed); strings.Contains(compact, "total") || strings.Contains(compact, "amount") {
		score += 30
	}
	if strings.Contains(trimmed, "/") {
		score += 10
	}
	if strings.Count(trimmed, "\n") > 8 {
		score += 10
	}
	return score
}

func compactOCRText(text string) string {
	lines := strings.Split(strings.ToLower(text), "\n")
	compacted := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		line = strings.TrimSpace(line)
		if line != "" {
			compacted = append(compacted, line)
		}
	}
	return strings.Join(compacted, "\n")
}

func mergeOCRTexts(candidates []scoredOCRText) string {
	seenLines := make(map[string]struct{})
	merged := make([]string, 0, 24)
	for _, candidate := range candidates {
		for _, line := range strings.Split(candidate.Text, "\n") {
			line = strings.Join(strings.Fields(strings.TrimSpace(line)), " ")
			if line == "" {
				continue
			}
			key := strings.ToLower(line)
			if _, ok := seenLines[key]; ok {
				continue
			}
			seenLines[key] = struct{}{}
			merged = append(merged, line)
		}
	}
	return strings.Join(merged, "\n")
}
