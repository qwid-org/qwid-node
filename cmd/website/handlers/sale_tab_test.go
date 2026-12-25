package handlers

import (
	"os"
	"strings"
	"testing"
)

// The Buy QWD tab is shown only while a usable sale is configured.
func TestBuyTabHiddenWithoutSale(t *testing.T) {
	src, err := os.ReadFile("../static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	const hidden = `id="tab-buy" style="display:none">`
	const shown = `id="tab-buy">`
	for _, k := range []string{"SALE_CONTRACT", "SALE_CHAIN_ID", "SALE_USDC", "SALE_DEPLOY_BLOCK"} {
		t.Setenv(k, "")
	}
	if page := string(RenderPage(src)); !strings.Contains(page, hidden) || strings.Contains(page, "{{") {
		t.Fatal("no sale configured: the tab must be hidden and no marker left")
	}
	t.Setenv("SALE_CONTRACT", "0x0000000000000000000000000000000000000001")
	t.Setenv("SALE_USDC", "0x0000000000000000000000000000000000000002")
	t.Setenv("SALE_CHAIN_ID", "not a number")
	if page := string(RenderPage(src)); !strings.Contains(page, hidden) {
		t.Fatal("misconfigured sale: the tab must be hidden")
	}
	t.Setenv("SALE_CHAIN_ID", "1")
	if page := string(RenderPage(src)); !strings.Contains(page, shown) || strings.Contains(page, hidden) {
		t.Fatal("configured sale: the tab must be shown")
	}
}
