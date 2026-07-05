package report

type CategoryTotal struct {
	Category string  `json:"category"`
	Type     string  `json:"type"`
	Amount   float64 `json:"amount"`
}

type MonthlyPoint struct {
	Month   string  `json:"month"`
	Income  float64 `json:"income"`
	Expense float64 `json:"expense"`
}

type Summary struct {
	TotalIncome      float64         `json:"total_income"`
	TotalExpense     float64         `json:"total_expense"`
	NetCashflow      float64         `json:"net_cashflow"`
	TransactionCount int             `json:"transaction_count"`
	CategoryTotals   []CategoryTotal `json:"category_totals"`
	MonthlyTrend     []MonthlyPoint  `json:"monthly_trend"`
}
