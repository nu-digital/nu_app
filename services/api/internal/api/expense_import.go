package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/enrichapply"
	"github.com/nu-digital/nu_app/services/api/internal/enrichdata"
	"github.com/nu-digital/nu_app/services/api/internal/expenseimport"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// 購入者の紐付けと、管理画面から実行する取り込み。設計: docs/design/phase3-accounting.md §27。
//   - 台帳の購入者名（`legacy_buyer_name`）は、メンバーのアカウントが無くても保持する。アカウントができたら、管理者が購入者名ごとに**一括で**紐付ける（別名を記録し、次の取り込みでも使う）。
//   - 未紐付けの購入履歴も、予算・支出・未精算の集計に**含まれる**（集計は購入者で絞らない）。紐付けの解除もできる（取り違えの訂正）。履歴・監査ログに残る。
//   - メンバーが卒業・退団（アカウントの停止）しても、紐付けと購入履歴・未精算の金額は残る（購入者別の未精算で追える）。

type memberOpt struct {
	ID          string `json:"id"`
	LoginID     string `json:"loginId"`
	DisplayName string `json:"displayName"`
	Status      string `json:"status"`
}

// legacyBuyers は GET /expense/legacy-buyers（Admin）。台帳の購入者名ごとの件数・金額・未精算・紐付けの状態と、メンバーの候補・選択肢。
func (s *server) legacyBuyers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.buyers.list", authz.Resource{}); !ok {
		return
	}
	ctx := r.Context()
	q := store.New(s.Pool)
	sum, err := q.LegacyBuyerSummary(ctx)
	if err != nil {
		s.internal(w, r)
		return
	}
	ms := []memberOpt{}
	rows, err := s.Pool.Query(ctx, `SELECT u.id::text, u.login_id, COALESCE(p.display_name, ''), u.status FROM users u LEFT JOIN profiles p ON p.user_id = u.id ORDER BY u.status = 'active' DESC, u.login_id`)
	if err != nil {
		s.internal(w, r)
		return
	}
	for rows.Next() {
		var m memberOpt
		if err := rows.Scan(&m.ID, &m.LoginID, &m.DisplayName, &m.Status); err != nil {
			rows.Close()
			s.internal(w, r)
			return
		}
		ms = append(ms, m)
	}
	rows.Close()
	members := make([]expenseimport.Member, 0, len(ms))
	for _, m := range ms {
		members = append(members, expenseimport.Member{LoginID: m.LoginID, DisplayName: m.DisplayName})
	}
	aliases := map[string]string{}
	if al, err := q.ListBuyerAliases(ctx); err == nil {
		for _, a := range al {
			aliases[a.Name] = a.UserID.String()
		}
	}
	type buyer struct {
		Name         string      `json:"name"`
		Linked       bool        `json:"linked"`
		LinkedUserID string      `json:"linkedUserId"`
		Count        int64       `json:"count"`
		PurchasedYen int64       `json:"purchasedYen"`
		UnsettledYen int64       `json:"unsettledYen"`
		Candidates   []memberOpt `json:"candidates"`
		_            struct{}
	}
	out := make([]buyer, 0, len(sum))
	for _, b := range sum {
		x := buyer{Name: b.Name.String, Linked: !b.Unlinked, Count: b.N, PurchasedYen: b.PurchasedYen, UnsettledYen: b.UnsettledYen, Candidates: []memberOpt{}}
		x.LinkedUserID = aliases[b.Name.String]
		if b.Unlinked {
			for _, c := range expenseimport.SuggestBuyers([]expenseimport.Item{{Row: expenseimport.Row{Buyer: b.Name.String}, Status: "settled"}}, members) {
				if c.LoginID == "" {
					continue
				}
				for _, m := range ms {
					if m.LoginID == c.LoginID {
						x.Candidates = append(x.Candidates, m)
					}
				}
			}
		}
		out = append(out, x)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"buyers": out, "members": ms})
}

// linkLegacyBuyer は POST /expense/legacy-buyers/link（Admin）`{name,userId}`。購入者名の**すべての購入履歴を一括で**メンバーに紐付け、別名を記録する。
func (s *server) linkLegacyBuyer(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.buyers.link", authz.Resource{})
	if !ok {
		return
	}
	var in struct {
		Name   string `json:"name"`
		UserID string `json:"userId"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	name, err := checkText(in.Name, "購入者名", 1, 100)
	uid, e2 := parseOptUUID(in.UserID)
	if err != nil || e2 != nil || !uid.Valid {
		s.writeTxErr(w, r, invalid("購入者名とメンバーを指定してください"))
		return
	}
	var n int
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, uid).Scan(&exists); err != nil || !exists {
			return invalid("メンバーが見つかりません")
		}
		ids, err := tx.Query(r.Context(), `SELECT id FROM expense_requests WHERE legacy_row_key IS NOT NULL AND legacy_buyer_name = $1 AND requester_id IS NULL`, name)
		if err != nil {
			return err
		}
		var reqs []pgtype.UUID
		for ids.Next() {
			var id pgtype.UUID
			if err := ids.Scan(&id); err != nil {
				ids.Close()
				return err
			}
			reqs = append(reqs, id)
		}
		ids.Close()
		if err := q.UpsertBuyerAlias(r.Context(), store.UpsertBuyerAliasParams{Name: name, UserID: uid, LinkedBy: a.Identity.UserID}); err != nil {
			return err
		}
		if _, err := q.LinkLegacyBuyer(r.Context(), store.LinkLegacyBuyerParams{LegacyBuyerName: pgtype.Text{String: name, Valid: true}, RequesterID: uid}); err != nil {
			return err
		}
		for _, id := range reqs {
			if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "link_buyer", Diff: []byte(`{}`), Note: "台帳の購入者「" + trunc(name, 50) + "」をメンバーに紐付け"}); err != nil {
				return err
			}
		}
		n = len(reqs)
		b, _ := json.Marshal(map[string]any{"count": n})
		return q.InsertAuditLog(r.Context(), store.InsertAuditLogParams{ActorUserID: a.Identity.UserID, Action: "expense.buyer_linked", TargetType: pgtype.Text{String: "user", Valid: true}, TargetID: pgtype.Text{String: uid.String(), Valid: true}, SummaryJson: b})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"linked": n})
}

// unlinkLegacyBuyer は POST /expense/legacy-buyers/unlink（Admin）`{name}`。紐付けを解除する（取り違えの訂正。購入履歴は失われず、購入者名のまま残る）。
func (s *server) unlinkLegacyBuyer(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.buyers.unlink", authz.Resource{})
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	name, err := checkText(in.Name, "購入者名", 1, 100)
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var n int
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		if err := q.DeleteBuyerAlias(r.Context(), name); err != nil {
			return err
		}
		ids, err := q.ListLegacyRequestIDsByBuyer(r.Context(), pgtype.Text{String: name, Valid: true})
		if err != nil {
			return err
		}
		c, err := q.UnlinkLegacyBuyer(r.Context(), pgtype.Text{String: name, Valid: true})
		if err != nil {
			return err
		}
		n = int(c)
		for _, id := range ids {
			if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "unlink_buyer", Diff: []byte(`{}`), Note: "台帳の購入者「" + trunc(name, 50) + "」の紐付けを解除"}); err != nil {
				return err
			}
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "expense.buyer_unlinked", map[string]any{"count": n})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"unlinked": n})
}

// unsettledByBuyer は GET /expense/unsettled（Admin）。購入者別の未精算（購入済みで未精算）。紐付け済み・未紐付け・アカウントが停止中（卒業・退団）の購入者を含み、精算の漏れを防ぐ。
func (s *server) unsettledByBuyer(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.unsettled", authz.Resource{}); !ok {
		return
	}
	q := store.New(s.Pool)
	year, err := s.resolveYear(r.Context(), q, r.URL.Query().Get("fiscalYearId"))
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	rows, err := q.UnsettledByBuyer(r.Context(), year)
	if err != nil {
		s.internal(w, r)
		return
	}
	type row struct {
		UserID       string `json:"userId"`
		DisplayName  string `json:"displayName"`
		UserStatus   string `json:"userStatus"` // active / disabled（卒業・退団）/ 空（未紐付け）
		LegacyName   string `json:"legacyName"`
		Count        int64  `json:"count"`
		UnsettledYen int64  `json:"unsettledYen"`
	}
	out := make([]row, 0, len(rows))
	var total int64
	for _, x := range rows {
		out = append(out, row{x.UserID, x.DisplayName, x.UserStatus, x.LegacyName, x.N, x.UnsettledYen})
		total += x.UnsettledYen
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out, "totalUnsettledYen": total})
}

// ---- 取り込みのジョブ ----

type importInput struct {
	Kind            string `json:"kind"` // ledger | enrichment | item_images
	Mode            string `json:"mode"` // dry_run | apply | auto
	CSV             string `json:"csv"`  // kind=ledger: 支出管理シートをCSVで書き出したもの（シートは変更しない）
	Year            string `json:"year"` // 年度の名前（購入日が無い行に使う。例: 2026年度）
	SkipBlank       bool   `json:"skipBlankStatus"`
	ExpectPurchased *int64 `json:"expectPurchasedYen"`
}

func importHash(in importInput) string {
	h := sha256.Sum256([]byte(strings.Join([]string{in.Kind, in.CSV, in.Year, fmt.Sprint(in.SkipBlank), fmt.Sprint(in.ExpectPurchased)}, "\x1f")))
	return hex.EncodeToString(h[:])
}

// createImport は POST /expense/imports（Admin）。取り込みを**バックグラウンドのジョブ**として開始する（同時に1つ）。
//   - dry_run: 最後まで実行して巻き戻す（何も書かない）。
//   - apply: **同じ入力のdry-runが24時間以内に成功している**ときだけ反映する。
//   - auto: dry-runして、**重大な問題が無ければそのまま反映**する。問題があれば反映せず**保留**（held）にして報告する。
//
// 元のGoogle Sheetsには何も書かない（入力はCSVだけ）。再実行しても重複しない。
func (s *server) createImport(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.imports.create", authz.Resource{})
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
	var in importInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if (in.Kind != "ledger" && in.Kind != "enrichment" && in.Kind != "item_images") || (in.Mode != "dry_run" && in.Mode != "apply" && in.Mode != "auto") {
		s.writeTxErr(w, r, invalid("種類（ledger・enrichment）と方式（dry_run・apply・auto）を指定してください"))
		return
	}
	if in.Kind == "item_images" && in.Mode == "apply" {
		in.Mode = "auto" // 画像補完は何度でも安全に実行でき（画像があるものには触れない）、dry-runの確認を要しない
	}
	if in.Kind == "ledger" && strings.TrimSpace(in.CSV) == "" {
		s.writeTxErr(w, r, invalid("支出管理シートのCSVが必要です"))
		return
	}
	if (in.Kind == "enrichment" || (in.Kind == "item_images" && in.Mode != "dry_run")) && s.Media == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "MEDIA_DISABLED", "画像の保存先（MEDIA_DIR）が設定されていません")
		return
	}
	hash := importHash(in)
	q := store.New(s.Pool)
	if in.Mode == "apply" {
		clean, err := q.HasCleanDryRun(r.Context(), store.HasCleanDryRunParams{Kind: in.Kind, InputHash: hash})
		if err != nil {
			s.internal(w, r)
			return
		}
		if !clean {
			httpx.Error(w, r, http.StatusConflict, "DRY_RUN_REQUIRED", "同じ入力のdry-runが、24時間以内に問題なく完了している必要があります。先にdry-runを実行してください（または方式「自動」を使う）")
			return
		}
	}
	job, err := q.CreateImportJob(r.Context(), store.CreateImportJobParams{Kind: in.Kind, Mode: in.Mode, InputHash: hash, StartedBy: a.Identity.UserID})
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			httpx.Error(w, r, http.StatusConflict, "BUSY", "別の取り込みを実行中です。終わってからもう一度お試しください")
			return
		}
		s.internal(w, r)
		return
	}
	go s.runImport(job.ID, in, a.Identity.UserID)
	httpx.JSON(w, http.StatusAccepted, map[string]any{"id": job.ID.String(), "status": "running"})
}

func (s *server) runImport(id pgtype.UUID, in importInput, actor pgtype.UUID) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	q := store.New(s.Pool)
	status, report := "failed", map[string]any{"error": "予期しないエラー"}
	defer func() {
		if rec := recover(); rec != nil {
			status, report = "failed", map[string]any{"error": "予期しないエラー（処理を中断しました）"}
		}
		b, _ := json.Marshal(report)
		fctx, c2 := context.WithTimeout(context.Background(), 10*time.Second)
		defer c2()
		_ = q.FinishImportJob(fctx, store.FinishImportJobParams{ID: id, Status: status, Report: b})
	}()
	switch in.Kind {
	case "ledger":
		rows, err := expenseimport.ParseCSV(strings.NewReader(in.CSV))
		if err != nil {
			report = map[string]any{"error": err.Error(), "problems": 1, "problemList": []string{err.Error()}}
			status = "held"
			return
		}
		items, problems, skipped := expenseimport.PlanWith(rows, in.SkipBlank)
		opts := expenseimport.Options{ActorID: actor, YearLabel: in.Year, Expect: in.ExpectPurchased}
		run := func(apply bool) (expenseimport.Report, error) {
			o := opts
			o.Apply = apply
			return expenseimport.Run(ctx, s.Pool, items, problems, o)
		}
		rep, err := run(false)
		if err != nil {
			report = map[string]any{"error": err.Error()}
			return
		}
		report = ledgerReport(rep, skipped, false)
		status = "done"
		if len(rep.Problems) > 0 { // 重大な問題（金額の不整合・年度が無い・カテゴリが無い等）→ 反映しない（保留）
			status = "held"
			return
		}
		if in.Mode == "dry_run" {
			return
		}
		rep, err = run(true)
		if err != nil {
			report = map[string]any{"error": err.Error()}
			status = "failed"
			return
		}
		report = ledgerReport(rep, skipped, true)
		if len(rep.Problems) > 0 {
			status = "held"
		}
	case "item_images":
		report, status = s.runItemImages(ctx, in.Mode == "dry_run", actor)
	case "enrichment":
		entries, err := enrichdata.Ledger2026()
		if err != nil {
			report = map[string]any{"error": "調査結果を読めません"}
			return
		}
		opts := enrichapply.Options{ActorID: actor}
		rep, err := enrichapply.Run(ctx, s.Pool, s.Media, s.fetcher(), entries, opts)
		if err != nil {
			report = map[string]any{"error": err.Error()}
			return
		}
		report = enrichReport(rep, false)
		status = "done"
		if len(rep.Problems) > 0 {
			status = "held"
			return
		}
		if in.Mode == "dry_run" {
			return
		}
		opts.Apply = true
		rep, err = enrichapply.Run(ctx, s.Pool, s.Media, s.fetcher(), entries, opts)
		if err != nil {
			report = map[string]any{"error": err.Error()}
			status = "failed"
			return
		}
		report = enrichReport(rep, true)
		if len(rep.Problems) > 0 {
			status = "held"
		}
	}
}

func ledgerReport(r expenseimport.Report, skipped []int, applied bool) map[string]any {
	flags := map[string]int{}
	for k, v := range r.FlagCounts {
		flags[k] = v
	}
	um := r.UnmappedBuyers
	sort.Strings(um)
	return map[string]any{"applied": applied && r.Applied, "problems": len(r.Problems), "problemList": r.Problems, "candidates": r.Totals.Count, "created": r.Created, "skipped": r.Skipped,
		"purchasedYen": r.Totals.PurchasedYen, "scheduledYen": r.Totals.ScheduledYen, "unsettledYen": r.Totals.UnsettledYen, "byStatus": r.Totals.ByStatus, "flagCounts": flags,
		"unlinkedBuyers": len(um), "blankStatusLines": skipped}
}

func enrichReport(r enrichapply.Report, applied bool) map[string]any {
	return map[string]any{"applied": applied && r.Applied, "problems": len(r.Problems), "problemList": r.Problems, "notes": r.Notes, "entries": r.Entries, "skipped": r.Skipped, "noMatch": r.NoMatch,
		"requestsUpdated": r.RequestsUpdated, "inventoryCreated": r.InventoryCreated, "inventoryAdded": r.InventoryAdded, "assetsCreated": r.AssetsCreated, "imagesStored": r.ImagesStored, "imagesFailed": r.ImagesFailed}
}

type importJobView struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Mode       string          `json:"mode"`
	Status     string          `json:"status"`
	Report     json.RawMessage `json:"report"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
}

func toImportView(j store.ImportJob) importJobView {
	return importJobView{j.ID.String(), j.Kind, j.Mode, j.Status, json.RawMessage(j.Report), j.StartedAt.Time, tsPtr(j.FinishedAt)}
}

func (s *server) getImport(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.imports.get", authz.Resource{}); !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	j, err := store.New(s.Pool).GetImportJob(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	if err != nil {
		s.internal(w, r)
		return
	}
	httpx.JSON(w, http.StatusOK, toImportView(j))
}

func (s *server) listImports(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.imports.list", authz.Resource{}); !ok {
		return
	}
	rows, err := store.New(s.Pool).ListImportJobs(r.Context())
	if err != nil {
		s.internal(w, r)
		return
	}
	items := make([]importJobView, 0, len(rows))
	for _, j := range rows {
		items = append(items, toImportView(j))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}
