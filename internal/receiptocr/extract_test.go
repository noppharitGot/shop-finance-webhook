package receiptocr

import "testing"

func TestExtractFields(t *testing.T) {
	text := `
	ใบเสร็จรับเงิน/ใบกำกับภาษี
	ร้านโชคดี มาร์ท
	เลขที่ใบเสร็จ 12345
	วันที่ 02/07/2569
	รวมสุทธิ 1,234.50
	`

	result := ExtractFields(text)

	if result.Title == "" {
		t.Fatalf("expected title")
	}
	if result.VendorName != "ร้านโชคดี มาร์ท" {
		t.Fatalf("expected vendor name, got %q", result.VendorName)
	}
	if result.Amount == nil || *result.Amount != 1234.50 {
		t.Fatalf("expected amount 1234.50, got %#v", result.Amount)
	}
	if result.ReceiptAt == nil || result.ReceiptAt.Year() != 2026 || int(result.ReceiptAt.Month()) != 7 || result.ReceiptAt.Day() != 2 {
		t.Fatalf("expected receipt date 2026-07-02, got %#v", result.ReceiptAt)
	}
}

func TestExtractFieldsFromPreprocessedMakroOCR(t *testing.T) {
	text := `
ใบ ส ่ ง ร อ ง / ใ บ ก ํ า ก ั บ ภา ษี / ใ บ เส ร ื อ ร ั บ เง ิ น
makro
วันที่ 19/06/2023
TOTAL 10 260 00
`

	result := ExtractFields(text)

	if result.VendorName == "" {
		t.Fatal("expected vendor")
	}
	if result.Amount == nil || *result.Amount != 10260.00 {
		t.Fatalf("expected amount 10260.00, got %#v", result.Amount)
	}
	if result.ReceiptAt == nil || result.ReceiptAt.Year() != 2023 || int(result.ReceiptAt.Month()) != 6 || result.ReceiptAt.Day() != 19 {
		t.Fatalf("expected receipt date 2023-06-19, got %#v", result.ReceiptAt)
	}
}

func TestExtractFieldsCollapsesSingleCharacterOCRNoise(t *testing.T) {
	text := `
ใ บ เ ส ร็ จ รั บ เ งิ น / ใ บ กำ กับ ภ า ษี
m a k r o
วันที่ 03/07/2026
TOTAL 5 610 50
`

	result := ExtractFields(text)

	if result.Title != "ใบเสร็จรับเงิน/ใบกำกับภาษี" {
		t.Fatalf("expected collapsed title, got %q", result.Title)
	}
	if result.VendorName != "makro" {
		t.Fatalf("expected collapsed vendor, got %q", result.VendorName)
	}
	if result.Amount == nil || *result.Amount != 5610.50 {
		t.Fatalf("expected amount 5610.50, got %#v", result.Amount)
	}
}

func TestExtractFieldsDetectsMakroAliasFromVendorLines(t *testing.T) {
	text := `
บ ริ ษั ท ซี พี แอ็กซ์ตร้า จํากัด (มหาชน)
อีเมล 66869720727@maknet.com
ใบเสร็จรับเงิน/ใบกำกับภาษี
วันที่ 03/07/2026
TOTAL 5,610.50
`

	result := ExtractFields(text)

	if result.VendorName != "makro" {
		t.Fatalf("expected vendor alias makro, got %q", result.VendorName)
	}
}

func TestExtractFieldsIgnoresAbsurdlyLargeAmountNoise(t *testing.T) {
	text := `
RECEIPT / TAX INVOICE
วันที่ 03/07/2026
Tax ID 0107567000414
TOTAL 333115000000
`

	result := ExtractFields(text)

	if result.Amount != nil {
		t.Fatalf("expected absurd amount to be ignored, got %#v", result.Amount)
	}
	if result.ReceiptAt == nil || result.ReceiptAt.Year() != 2026 || int(result.ReceiptAt.Month()) != 7 || result.ReceiptAt.Day() != 3 {
		t.Fatalf("expected receipt date 2026-07-03, got %#v", result.ReceiptAt)
	}
}
