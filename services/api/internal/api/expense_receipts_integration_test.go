//go:build integration

package api_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeDrive は領収書の保存先の偽物（メモリ）。本物のGoogle Driveには接続しない。
type fakeDrive struct {
	mu      sync.Mutex
	files   map[string][]byte
	folders map[string]string // parent/name → id
	uploads []string          // 親フォルダ/ファイル名
	fail    error
}

func newFakeDrive() *fakeDrive {
	return &fakeDrive{files: map[string][]byte{}, folders: map[string]string{}}
}
func (f *fakeDrive) Root() string { return "ROOT" }
func (f *fakeDrive) EnsureFolder(_ context.Context, parent, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", f.fail
	}
	if parent == "" {
		parent = "ROOT"
	}
	k := parent + "/" + name
	if id, ok := f.folders[k]; ok {
		return id, nil
	}
	id := "DIR-" + k
	f.folders[k] = id
	return id, nil
}
func (f *fakeDrive) Upload(_ context.Context, parent, name, mime string, data []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", f.fail
	}
	id := fmt.Sprintf("FILE-%d", len(f.files)+1)
	f.files[id] = append([]byte(nil), data...)
	f.uploads = append(f.uploads, parent+"|"+name)
	return id, nil
}
func (f *fakeDrive) Download(_ context.Context, id string, max int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.files[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return b, nil
}
func (f *fakeDrive) Exists(_ context.Context, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.files[id]
	return ok, nil
}

var pdfBytes = []byte("%PDF-1.4\n1 0 obj<<>>endobj\n%%EOF")
var pngBytes = append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, []byte("rest-of-png")...)

func (e *env) uploadReceipt(a actor, reqID, filename string, data []byte, extra map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", filename)
	_, _ = fw.Write(data)
	for k, v := range extra {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	return e.as(a, "POST", "/expense/requests/"+reqID+"/receipts", buf.String(), withHeader("Content-Type", mw.FormDataContentType()))
}

// purchasedRequest は購入報告まで進めた申請を用意する。
func purchasedRequest(t *testing.T, e *env, alice, root actor, cat, proj string) string {
	t.Helper()
	_, r := e.exCreate(alice, reqBody(cat, proj, ""))
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	if code, _, body := e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":4360,"purchasedOn":"2026-11-02"}`); code != 200 {
		t.Fatalf("購入報告: %d %s", code, body)
	}
	return r.ID
}

// 領収書の提出→確認→精算の流れ。Driveには原本がそのまま入り、ファイル名に個人情報が入らない。
func TestReceiptFlowSubmitVerifySettle(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	dr := newFakeDrive()
	e.drive = dr
	e.h = e.build()
	id := purchasedRequest(t, e, alice, root, cat, proj)

	// 他人・管理者は提出できない。形式が違うものは受け付けない
	if rec := e.uploadReceipt(bob, id, "r.pdf", pdfBytes, nil); rec.Code != 403 {
		t.Errorf("他人が提出できた: %d", rec.Code)
	}
	if rec := e.uploadReceipt(root, id, "r.pdf", pdfBytes, nil); rec.Code != 403 {
		t.Errorf("管理者が他人の領収書を提出できた: %d", rec.Code)
	}
	if rec := e.uploadReceipt(alice, id, "evil.pdf", []byte("<script>alert(1)</script>"), nil); rec.Code != 422 {
		t.Errorf("拡張子だけPDFの偽ファイルを受け付けた: %d", rec.Code)
	}
	rec := e.uploadReceipt(alice, id, "領収書 山田太郎.pdf", pdfBytes, nil)
	if rec.Code != 201 {
		t.Fatalf("提出: %d %s", rec.Code, rec.Body)
	}
	var r1 struct{ ID, Status, Mime string }
	decode(t, rec, &r1)
	if r1.Status != "submitted" || r1.Mime != "application/pdf" {
		t.Errorf("%+v", r1)
	}
	// Driveに原本がそのまま入り、フォルダは 年度/月/カテゴリ、名前に氏名・商品名が無い
	if len(dr.uploads) != 1 || !strings.HasSuffix(dr.uploads[0], "|2026-11-02_E-"+strings.TrimPrefix(strings.Split(dr.uploads[0], "_E-")[1], "")) && !strings.Contains(dr.uploads[0], "2026-11-02_E-") {
		t.Errorf("ファイル名: %v", dr.uploads)
	}
	if strings.Contains(dr.uploads[0], "山田") || strings.Contains(dr.uploads[0], "テーブル") || !strings.Contains(dr.uploads[0], "DIR-DIR-DIR-ROOT/2026年度/2026-11/物品") {
		t.Errorf("フォルダ・名前: %v", dr.uploads)
	}
	if !bytes.Equal(dr.files["FILE-1"], pdfBytes) {
		t.Error("原本が改変されている")
	}
	// 申請は確認待ちになる。同じ内容の二重提出は拒否
	var st string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM expense_requests WHERE id=$1`, id).Scan(&st)
	if st != "receipt_submitted" {
		t.Errorf("状態: %s", st)
	}
	if rec := e.uploadReceipt(alice, id, "again.pdf", pdfBytes, nil); rec.Code != 409 {
		t.Errorf("二重提出: %d", rec.Code)
	}
	// 閲覧: 申請者本人と管理者のみ。原本がそのまま返る
	if rec := e.as(bob, "GET", "/expense/receipts/"+r1.ID+"/file", ""); rec.Code != 403 {
		t.Errorf("他人が閲覧できた: %d", rec.Code)
	}
	rec = e.as(alice, "GET", "/expense/receipts/"+r1.ID+"/file", "")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), pdfBytes) || rec.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Errorf("本人の閲覧: %d %v", rec.Code, rec.Header())
	}
	if rec := e.as(root, "GET", "/expense/receipts/"+r1.ID+"/file", ""); rec.Code != 200 {
		t.Errorf("管理者の閲覧: %d", rec.Code)
	}
	// 差し戻しは理由が必要。差し戻すと購入済みに戻り、再提出できる
	if rec := e.as(root, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"rejected"}`); rec.Code != 422 {
		t.Errorf("理由なしの差し戻し: %d", rec.Code)
	}
	if rec := e.as(alice, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"verified"}`); rec.Code != 403 {
		t.Errorf("申請者が自分で確認できた: %d", rec.Code)
	}
	if rec := e.as(root, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"rejected","note":"金額が読めない"}`); rec.Code != 200 {
		t.Fatalf("差し戻し: %d %s", rec.Code, rec.Body)
	}
	rec = e.uploadReceipt(alice, id, "r2.png", pngBytes, nil)
	if rec.Code != 201 {
		t.Fatalf("再提出: %d %s", rec.Code, rec.Body)
	}
	var r2 struct{ ID string }
	decode(t, rec, &r2)
	// 確認 → 精算
	if rec := e.as(root, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"verified","note":"OK"}`); rec.Code != 200 {
		t.Fatalf("確認: %d %s", rec.Code, rec.Body)
	}
	if code, g, body := e.exTransition(root, id, `{"to":"settled"}`); code != 200 || g.Status != "settled" {
		t.Fatalf("精算: %d %s", code, body)
	}
	// 確認後の差し替え: 旧ファイルは残り（superseded）、再確認待ちに戻る…は精算後は不可（終端）
	if rec := e.uploadReceipt(alice, id, "late.png", append(pngBytes, 'x'), map[string]string{"replaces": r2.ID}); rec.Code != 409 {
		t.Errorf("精算後の提出: %d", rec.Code)
	}
	// 領収書は全て残っている（削除できない）。旧ファイルもDriveに残る
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_receipts WHERE request_id=$1`, id).Scan(&n)
	if n != 2 || len(dr.files) != 2 {
		t.Errorf("領収書の数: DB %d・Drive %d", n, len(dr.files))
	}
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM expense_receipts`); err == nil {
		t.Error("領収書を削除できた")
	}
	// 通知: 提出2回・確認/差し戻し2回。ファイル名・氏名は入らない
	var all string
	_ = e.pool.QueryRow(context.Background(), `SELECT string_agg(payload_json::text, ' ') FROM notification_outbox WHERE event_type LIKE 'expense.receipt_%'`).Scan(&all)
	if strings.Contains(all, "山田") || strings.Contains(all, ".pdf") {
		t.Errorf("通知に領収書のファイル名・氏名が入っている: %s", all)
	}
}

// 確認済みの申請の領収書を差し替えると、旧ファイルは残り、再確認待ちに戻る。
func TestReceiptReplaceKeepsOldFileAndReopensVerification(t *testing.T) {
	e, alice, _, root, _, cat, proj := exSetup(t)
	dr := newFakeDrive()
	e.drive = dr
	e.h = e.build()
	id := purchasedRequest(t, e, alice, root, cat, proj)
	var r1 struct{ ID string }
	decode(t, e.uploadReceipt(alice, id, "a.pdf", pdfBytes, nil), &r1)
	e.as(root, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"verified"}`)
	rec := e.uploadReceipt(alice, id, "b.png", pngBytes, map[string]string{"replaces": r1.ID})
	if rec.Code != 201 {
		t.Fatalf("差し替え: %d %s", rec.Code, rec.Body)
	}
	var st, old string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM expense_requests WHERE id=$1`, id).Scan(&st)
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM expense_receipts WHERE id=$1`, r1.ID).Scan(&old)
	if st != "receipt_submitted" || old != "superseded" || len(dr.files) != 2 {
		t.Errorf("申請 %s・旧領収書 %s・Drive %d件", st, old, len(dr.files))
	}
	if rec := e.uploadReceipt(alice, id, "c.png", append(pngBytes, 'y'), map[string]string{"replaces": "00000000-0000-0000-0000-000000000000"}); rec.Code != 422 {
		t.Errorf("存在しない差し替え対象: %d", rec.Code)
	}
}

// Driveに保存できなかったら、提出済みにしない（502）。直せば再試行できる。未設定なら503。
func TestReceiptDriveFailureLeavesNothingChanged(t *testing.T) {
	e, alice, _, root, _, cat, proj := exSetup(t)
	id := purchasedRequest(t, e, alice, root, cat, proj)
	if rec := e.uploadReceipt(alice, id, "a.pdf", pdfBytes, nil); rec.Code != 503 {
		t.Errorf("未設定: %d", rec.Code)
	}
	dr := newFakeDrive()
	dr.fail = errors.New("boom")
	e.drive = dr
	e.h = e.build()
	if rec := e.uploadReceipt(alice, id, "a.pdf", pdfBytes, nil); rec.Code != http.StatusBadGateway {
		t.Errorf("Drive障害: %d", rec.Code)
	}
	var st string
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM expense_requests WHERE id=$1`, id).Scan(&st)
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_receipts`).Scan(&n)
	if st != "purchased" || n != 0 {
		t.Errorf("失敗したのに変わった: %s %d", st, n)
	}
	dr.fail = nil
	if rec := e.uploadReceipt(alice, id, "a.pdf", pdfBytes, nil); rec.Code != 201 {
		t.Errorf("再試行: %d %s", rec.Code, rec.Body)
	}
	// 購入報告の前は提出できない
	_, early := e.exCreate(alice, reqBody(cat, proj, ""))
	if rec := e.uploadReceipt(alice, early.ID, "a.pdf", append(pdfBytes, 'z'), nil); rec.Code != 409 {
		t.Errorf("購入前の提出: %d", rec.Code)
	}
}
