package receiptocr

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type ExtractedReceipt struct {
	Title      string
	VendorName string
	Amount     *float64
	ReceiptAt  *time.Time
	OCRText    string
}

var (
	looseAmountRegex = regexp.MustCompile(`\d[\d., ]{0,24}\d`)
	dateRegexes      = []*regexp.Regexp{
		regexp.MustCompile(`\b(\d{4})[-/](\d{1,2})[-/](\d{1,2})\b`),
		regexp.MustCompile(`\b(\d{1,2})[-/](\d{1,2})[-/](\d{2,4})\b`),
		regexp.MustCompile(`\b(\d{1,2})\s+([A-Za-z]{3,9})\s+(\d{4})\b`),
	}
	dateKeywordRegex     = regexp.MustCompile(`(?i)(date|invoicedate|deliverydate|salesorderdate|วันที่|วันที|ลงวันที่)`)
	dateCompactRegex     = regexp.MustCompile(`\b(\d{2})(\d{2})(\d{4})\b`)
	receiptTitleKeywords = []string{"receipt", "tax invoice", "invoice", "bill", "ใบเสร็จ", "ใบกำกับภาษี", "ใบรับเงิน", "deliverynote"}
	amountKeywords       = []string{"total", "grand total", "amount due", "net amount", "net", "ยอดสุทธิ", "รวมสุทธิ", "รวม", "สุทธิ", "deposit", "vat amount", "total due"}
	vendorStopWords      = []string{"customer name", "invoice no", "tax id", "vat", "branch", "time", "cashier", "วันที่", "date", "article no", "description", "unit price", "total", "เลขที่ใบเสร็จ"}
	spaceCompactor       = strings.NewReplacer(" ", "", "\t", "", "\n", "")
	thaiDigitReplacer    = strings.NewReplacer("๐", "0", "๑", "1", "๒", "2", "๓", "3", "๔", "4", "๕", "5", "๖", "6", "๗", "7", "๘", "8", "๙", "9")
)

type vendorAliasRule struct {
	match  []string
	vendor string
}

var vendorAliasRules = []vendorAliasRule{
	{match: []string{"makro", "maknet", "ซีพีแอ็กซ์ตร้า", "cpaxtra"}, vendor: "makro"},
}

const maxPlausibleReceiptAmount = 1000000.0

func ExtractFields(rawText string) ExtractedReceipt {
	text := normalizeOCRText(rawText)
	lines := meaningfulLines(text)

	result := ExtractedReceipt{OCRText: text}
	result.Title = detectTitle(lines)
	result.VendorName = detectVendor(lines)
	result.Amount = detectAmount(lines)
	result.ReceiptAt = detectDate(lines)

	if result.Title == "" {
		result.Title = result.VendorName
	}
	if result.VendorName == "" {
		result.VendorName = result.Title
	}

	return result
}

func normalizeOCRText(raw string) string {
	lines := strings.Split(raw, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.Join(strings.Fields(thaiDigitReplacer.Replace(strings.TrimSpace(line))), " ")
		trimmed = normalizeSpacedOCRLine(trimmed)
		if trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return strings.Join(cleaned, "\n")
}

func meaningfulLines(text string) []string {
	if text == "" {
		return nil
	}

	parts := strings.Split(text, "\n")
	lines := make([]string, 0, len(parts))
	for _, part := range parts {
		line := strings.TrimSpace(part)
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func detectTitle(lines []string) string {
	for _, line := range lines {
		lower := strings.ToLower(line)
		compact := compactForMatching(line)
		for _, keyword := range receiptTitleKeywords {
			k := compactForMatching(keyword)
			if strings.Contains(lower, keyword) || strings.Contains(compact, k) {
				return normalizeLabelLine(line)
			}
		}
	}

	if len(lines) > 0 {
		return normalizeLabelLine(lines[0])
	}
	return ""
}

func detectVendor(lines []string) string {
	if alias := detectVendorAlias(lines); alias != "" {
		return alias
	}

	for _, line := range lines {
		lower := strings.ToLower(line)
		compact := compactForMatching(line)
		if containsAny(lower, receiptTitleKeywords) || containsAny(compact, compactKeywords(receiptTitleKeywords)) {
			continue
		}
		if strings.Contains(line, "/") || strings.Contains(line, "|") {
			continue
		}
		if looksLikeMetaLine(lower, compact) {
			continue
		}
		if containsAny(lower, amountKeywords) || containsAny(compact, compactKeywords(amountKeywords)) {
			continue
		}
		if len(strings.Fields(line)) > 8 {
			continue
		}
		if alphaCount(line) < 3 {
			continue
		}
		return normalizeLabelLine(line)
	}
	return ""
}

func detectVendorAlias(lines []string) string {
	for _, line := range lines {
		lower := strings.ToLower(line)
		compact := compactForMatching(line)
		for _, rule := range vendorAliasRules {
			for _, match := range rule.match {
				needle := compactForMatching(match)
				if strings.Contains(lower, strings.ToLower(match)) || strings.Contains(compact, needle) {
					return rule.vendor
				}
			}
		}
	}
	return ""
}

func normalizeLabelLine(value string) string {
	return strings.TrimSpace(normalizeSpacedOCRLine(value))
}

func normalizeSpacedOCRLine(value string) string {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) < 4 {
		return strings.TrimSpace(value)
	}

	singleish := 0
	for _, field := range fields {
		if isSingleOCRToken(field) {
			singleish++
		}
	}

	if singleish*100/len(fields) < 60 {
		return strings.Join(fields, " ")
	}

	return strings.Join(fields, "")
}

func isSingleOCRToken(value string) bool {
	runeCount := utf8.RuneCountInString(value)
	if runeCount == 0 || runeCount > 2 {
		return false
	}

	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}

	return false
}

func detectAmount(lines []string) *float64 {
	var fallback *float64
	for _, line := range lines {
		lineLower := strings.ToLower(line)
		compact := compactForMatching(line)
		hasAmountKeyword := containsAny(lineLower, amountKeywords) || containsAny(compact, compactKeywords(amountKeywords))
		if !hasAmountKeyword && (looksLikeMetaLine(lineLower, compact) || dateKeywordRegex.MatchString(line) || dateKeywordRegex.MatchString(compact)) {
			continue
		}

		candidates := findAmountCandidates(line)
		if len(candidates) == 0 {
			continue
		}

		if hasAmountKeyword {
			return maxAmount(candidates)
		}

		bestOnLine := maxAmount(candidates)
		if fallback == nil || (bestOnLine != nil && *bestOnLine > *fallback) {
			fallback = bestOnLine
		}
	}
	return fallback
}

func detectDate(lines []string) *time.Time {
	for _, line := range lines {
		compact := compactForMatching(line)
		for _, candidate := range []string{line, compact} {
			for _, rx := range dateRegexes {
				matches := rx.FindStringSubmatch(candidate)
				if len(matches) == 0 {
					continue
				}
				if parsed, ok := parseDateMatches(matches); ok {
					return parsed
				}
			}
		}

		if dateKeywordRegex.MatchString(line) || dateKeywordRegex.MatchString(compact) {
			matches := dateCompactRegex.FindStringSubmatch(compact)
			if len(matches) == 4 {
				if parsed, ok := parseDateMatches(matches); ok {
					return parsed
				}
			}
		}
	}
	return nil
}

func parseDateMatches(matches []string) (*time.Time, bool) {
	switch len(matches) {
	case 4:
		if len(matches[2]) >= 3 {
			if month, err := time.Parse("Jan", matches[2][:3]); err == nil {
				day, dayErr := strconv.Atoi(matches[1])
				year, yearErr := strconv.Atoi(matches[3])
				if dayErr == nil && yearErr == nil {
					t := time.Date(normalizeYear(year), month.Month(), day, 0, 0, 0, 0, time.UTC)
					return &t, true
				}
			}
		}

		a, errA := strconv.Atoi(matches[1])
		b, errB := strconv.Atoi(matches[2])
		c, errC := strconv.Atoi(matches[3])
		if errA != nil || errB != nil || errC != nil {
			return nil, false
		}

		year := normalizeYear(c)
		if a > 31 {
			year = normalizeYear(a)
			t := time.Date(year, time.Month(b), c, 0, 0, 0, 0, time.UTC)
			if validDate(t, year, b, c) {
				return &t, true
			}
			return nil, false
		}

		t := time.Date(year, time.Month(b), a, 0, 0, 0, 0, time.UTC)
		if validDate(t, year, b, a) {
			return &t, true
		}
		return nil, false
	default:
		return nil, false
	}
}

func findAmountCandidates(value string) []float64 {
	matches := looseAmountRegex.FindAllString(value, -1)
	candidates := make([]float64, 0, len(matches))
	for _, match := range matches {
		parsed, ok := parseLooseAmount(match)
		if ok && isPlausibleReceiptAmount(parsed) {
			candidates = append(candidates, parsed)
		}
	}
	return candidates
}

func parseLooseAmount(value string) (float64, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, false
	}

	normalized := thaiDigitReplacer.Replace(trimmed)
	normalized = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsDigit(r):
			return r
		case r == '.' || r == ',' || unicode.IsSpace(r):
			return r
		default:
			return -1
		}
	}, normalized)

	parts := strings.FieldsFunc(normalized, func(r rune) bool {
		return r == '.' || r == ',' || unicode.IsSpace(r)
	})
	if len(parts) == 0 {
		return 0, false
	}

	digitsOnly := strings.Join(parts, "")
	if digitsOnly == "" {
		return 0, false
	}

	if len(parts) >= 2 && len(parts[len(parts)-1]) == 2 {
		whole := strings.Join(parts[:len(parts)-1], "")
		if whole == "" {
			whole = "0"
		}
		parsed, err := strconv.ParseFloat(whole+"."+parts[len(parts)-1], 64)
		return parsed, err == nil
	}

	parsed, err := strconv.ParseFloat(digitsOnly, 64)
	return parsed, err == nil
}

func compactForMatching(value string) string {
	value = strings.ToLower(thaiDigitReplacer.Replace(value))
	value = spaceCompactor.Replace(value)
	value = strings.ReplaceAll(value, "โน๊ต", "note")
	value = strings.ReplaceAll(value, "involce", "invoice")
	value = strings.ReplaceAll(value, "involos", "invoice")
	value = strings.ReplaceAll(value, "recelpt", "receipt")
	return value
}

func compactKeywords(keywords []string) []string {
	result := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		result = append(result, compactForMatching(keyword))
	}
	return result
}

func alphaCount(value string) int {
	count := 0
	for _, r := range value {
		if unicode.IsLetter(r) {
			count++
		}
	}
	return count
}

func validDate(t time.Time, year, month, day int) bool {
	return t.Year() == year && int(t.Month()) == month && t.Day() == day
}

func normalizeYear(year int) int {
	switch {
	case year >= 2400:
		return year - 543
	case year < 100:
		return 2000 + year
	default:
		return year
	}
}

func maxAmount(values []float64) *float64 {
	var best *float64
	for _, value := range values {
		if best == nil || value > *best {
			valueCopy := value
			best = &valueCopy
		}
	}
	return best
}

func isPlausibleReceiptAmount(value float64) bool {
	return value > 0 && value <= maxPlausibleReceiptAmount
}

func containsAny(value string, keywords []string) bool {
	for _, keyword := range keywords {
		if strings.Contains(value, keyword) {
			return true
		}
	}
	return false
}

func looksLikeMetaLine(line, compact string) bool {
	return containsAny(line, vendorStopWords) || containsAny(compact, compactKeywords(vendorStopWords))
}

func (r ExtractedReceipt) String() string {
	amount := ""
	if r.Amount != nil {
		amount = fmt.Sprintf("%.2f", *r.Amount)
	}
	date := ""
	if r.ReceiptAt != nil {
		date = r.ReceiptAt.Format(time.RFC3339)
	}
	return fmt.Sprintf("title=%q vendor=%q amount=%s date=%s", r.Title, r.VendorName, amount, date)
}
