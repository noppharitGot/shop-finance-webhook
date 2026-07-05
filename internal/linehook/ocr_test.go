package linehook

import (
	"testing"

	"github.com/user/shop-finance-manager/internal/receiptocr"
)

func TestChooseBestOCRTextMergesUsefulCandidates(t *testing.T) {
	text := chooseBestOCRText([]string{
		"makro",
		"วันที่ 20/06/2023",
		"TOTAL 10 260 00",
		"Delivery Receipt/Receipt/Tax Invoice",
	})

	fields := receiptocr.ExtractFields(text)
	if fields.VendorName == "" {
		t.Fatalf("expected vendor from merged OCR text, got %q", text)
	}
	if fields.Amount == nil || *fields.Amount != 10260.00 {
		t.Fatalf("expected amount 10260.00 from merged OCR text, got %#v (text=%q)", fields.Amount, text)
	}
	if fields.ReceiptAt == nil || fields.ReceiptAt.Year() != 2023 || int(fields.ReceiptAt.Month()) != 6 || fields.ReceiptAt.Day() != 20 {
		t.Fatalf("expected receipt date 2023-06-20 from merged OCR text, got %#v (text=%q)", fields.ReceiptAt, text)
	}
}

func TestCompactOCRTextDeduplicatesSpacingNoise(t *testing.T) {
	compacted := compactOCRText("  makro \n\n TOTAL   10 260 00 \n")
	expected := "makro\ntotal 10 260 00"
	if compacted != expected {
		t.Fatalf("expected %q, got %q", expected, compacted)
	}
}
