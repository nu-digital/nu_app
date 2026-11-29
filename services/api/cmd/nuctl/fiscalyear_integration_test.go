//go:build integration

package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/nu-digital/nu_app/services/api/internal/testutil/pgtest"
)

func TestInitFiscalYearDryRunApplyAndNoOverwrite(t *testing.T) {
	pool, dsn := pgtest.New(t)
	get := func(k string) string {
		if k == "DATABASE_URL" {
			return dsn
		}
		return os.Getenv(k)
	}
	args := []string{"--label", "2026年度", "--starts", "2026-04-01", "--ends", "2027-03-31", "--alloc", "物品費=689000,印刷費=115000,交通費=80000,通信運搬費=16000", "--budget", "900000"}
	run1 := func(extra ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := runInitFiscalYear(context.Background(), append(append([]string{}, args...), extra...), get, &out, &errb)
		return code, out.String(), errb.String()
	}
	count := func() int {
		var n int
		_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM fiscal_years`).Scan(&n)
		return n
	}
	if code, out, _ := run1(); code != 0 || !strings.Contains(out, "dry-run") || count() != 0 {
		t.Fatalf("dry-run: %d %s（年度 %d）", code, out, count())
	}
	if code, out, _ := run1("--apply"); code != 0 || !strings.Contains(out, "作成しました") || count() != 1 {
		t.Fatalf("apply: %d %s", code, out)
	}
	var sum, initial int64
	_ = pool.QueryRow(context.Background(), `SELECT sum(amount_yen), sum(initial_yen) FROM budget_allocations`).Scan(&sum, &initial)
	if sum != 900000 || initial != 900000 {
		t.Errorf("予算枠: %d %d", sum, initial)
	}
	if code, _, errs := run1("--apply"); code != 3 || !strings.Contains(errs, "既にあります") || count() != 1 {
		t.Errorf("既存の年度を上書きした: %d %s", code, errs)
	}
	bad := append([]string{}, args...)
	bad[len(bad)-1] = "899999"
	var out, errb bytes.Buffer
	if code := runInitFiscalYear(context.Background(), append(bad[:0:0], append(bad, "--apply")...), get, &out, &errb); code == 0 {
		t.Error("合計の不一致を受け付けた")
	}
}
