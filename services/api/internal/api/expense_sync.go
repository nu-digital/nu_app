package api

import (
	"net/http"
	"time"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/sheetsync"
)

// syncStatus は GET /expense/sync（Admin）。台帳（Google Sheets）への同期の状態を見る。内容（金額・件名）は返さない。
func (s *server) syncStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.sync.status", authz.Resource{}); !ok {
		return
	}
	ctx := r.Context()
	counts := map[string]int{"pending": 0, "done": 0, "conflict": 0, "dead": 0}
	rows, err := s.Pool.Query(ctx, `SELECT status, count(*) FROM sheet_sync_jobs GROUP BY status`)
	if err != nil {
		s.internal(w, r)
		return
	}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			rows.Close()
			s.internal(w, r)
			return
		}
		counts[st] = n
	}
	rows.Close()
	type stuck struct {
		Number    string    `json:"number"`
		ID        string    `json:"requestId"`
		Status    string    `json:"status"`
		Attempts  int       `json:"attempts"`
		LastError string    `json:"lastError"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	stucks := []stuck{}
	rows, err = s.Pool.Query(ctx, `SELECT 'E-' || lpad(r.seq::text, 5, '0'), j.request_id::text, j.status, j.attempts, COALESCE(j.last_error, ''), j.updated_at
	  FROM sheet_sync_jobs j JOIN expense_requests r ON r.id = j.request_id WHERE j.status IN ('conflict', 'dead', 'pending') AND (j.status <> 'pending' OR j.attempts > 0) ORDER BY j.updated_at DESC LIMIT 100`)
	if err != nil {
		s.internal(w, r)
		return
	}
	for rows.Next() {
		var x stuck
		if err := rows.Scan(&x.Number, &x.ID, &x.Status, &x.Attempts, &x.LastError, &x.UpdatedAt); err != nil {
			rows.Close()
			s.internal(w, r)
			return
		}
		stucks = append(stucks, x)
	}
	rows.Close()
	type logRow struct {
		At     time.Time `json:"at"`
		Number string    `json:"number"`
		Mode   string    `json:"mode"`
		Action string    `json:"action"`
		Detail string    `json:"detail"`
	}
	logs := []logRow{}
	rows, err = s.Pool.Query(ctx, `SELECT l.at, COALESCE('E-' || lpad(r.seq::text, 5, '0'), ''), l.mode, l.action, l.detail FROM sheet_sync_log l LEFT JOIN expense_requests r ON r.id = l.request_id ORDER BY l.id DESC LIMIT 50`)
	if err != nil {
		s.internal(w, r)
		return
	}
	for rows.Next() {
		var x logRow
		if err := rows.Scan(&x.At, &x.Number, &x.Mode, &x.Action, &x.Detail); err != nil {
			rows.Close()
			s.internal(w, r)
			return
		}
		logs = append(logs, x)
	}
	rows.Close()
	httpx.JSON(w, http.StatusOK, map[string]any{"mode": string(sheetsync.ParseMode(s.Cfg.SheetsSyncMode)), "counts": counts, "stuck": stucks, "log": logs})
}

// syncRetry は POST /expense/sync/{id}/retry（Admin）。競合・失敗で止まった同期を待ちに戻す。
func (s *server) syncRetry(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.sync.retry", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	tag, err := s.Pool.Exec(r.Context(), `UPDATE sheet_sync_jobs SET status='pending', attempts=0, next_attempt_at=now(), last_error=NULL, updated_at=now() WHERE request_id=$1 AND status IN ('conflict','dead')`, id)
	if err != nil {
		s.internal(w, r)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.Error(w, r, http.StatusConflict, "NOT_STUCK", "再試行が必要な同期ではありません")
		return
	}
	_, _ = s.Pool.Exec(r.Context(), `INSERT INTO audit_logs (actor_user_id, action, target_type, target_id, summary_json) VALUES ($1, 'expense.sync_retry', 'expense_request', $2, '{}')`, a.Identity.UserID, id.String())
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
}
