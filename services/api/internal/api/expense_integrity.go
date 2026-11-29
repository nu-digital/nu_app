package api

import (
	"net/http"
	"time"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/jobs"
)

// 整合性のチェック（Drive・DB・台帳）。定期ジョブ（jobs.Runner）の結果を見る・今すぐ実行する。設計: docs/design/phase3-accounting.md §25。

func (s *server) integrityRunner() *jobs.Runner {
	return &jobs.Runner{Pool: s.Pool, Drive: s.Drive, AppBaseURL: s.Cfg.AppBaseURL, Log: s.Log, ReceiptPendingDays: s.Cfg.ReceiptPendingDays}
}

// integrityStatus は GET /expense/integrity（Admin）。開いている問題と、最後の実行。
func (s *server) integrityStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.integrity.status", authz.Resource{}); !ok {
		return
	}
	ctx := r.Context()
	type issue struct {
		ID        int64     `json:"id"`
		Kind      string    `json:"kind"`
		RefID     string    `json:"refId"`
		Detail    string    `json:"detail"`
		FirstSeen time.Time `json:"firstSeen"`
	}
	issues := []issue{}
	rows, err := s.Pool.Query(ctx, `SELECT id, kind, ref_id, detail, first_seen FROM integrity_issues WHERE resolved_at IS NULL ORDER BY first_seen DESC LIMIT 200`)
	if err != nil {
		s.internal(w, r)
		return
	}
	for rows.Next() {
		var x issue
		if err := rows.Scan(&x.ID, &x.Kind, &x.RefID, &x.Detail, &x.FirstSeen); err != nil {
			rows.Close()
			s.internal(w, r)
			return
		}
		issues = append(issues, x)
	}
	rows.Close()
	var last *time.Time
	var checked int
	var drive bool
	if err := s.Pool.QueryRow(ctx, `SELECT at, receipts_checked, drive_checked FROM integrity_runs ORDER BY id DESC LIMIT 1`).Scan(&last, &checked, &drive); err != nil {
		last = nil
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"issues": issues, "lastRunAt": last, "receiptsChecked": checked, "driveChecked": drive, "driveConfigured": s.Drive != nil})
}

// runIntegrity は POST /expense/integrity/run（Admin）。今すぐチェックする（読み取りだけ。勝手に直さない）。
func (s *server) runIntegrity(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.integrity.run", authz.Resource{}); !ok {
		return
	}
	res, err := s.integrityRunner().CheckIntegrity(r.Context())
	if err != nil {
		s.internal(w, r)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"receiptsChecked": res.ReceiptsChecked, "newIssues": res.NewIssues, "openIssues": res.OpenIssues})
}
