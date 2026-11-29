"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";

import AppShell from "@/components/AppShell";
import { AdminOnly, ExpenseNav, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import Checkbox from "@/components/ui/Checkbox";
import SegmentedControl from "@/components/ui/SegmentedControl";
import { EmptyState, Loading } from "@/components/ui/States";
import TextField from "@/components/ui/TextField";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import {
  DEFAULT_EXPECT_YEN, DEFAULT_YEAR, blankLines, countMap, fileProblem, getImport, importBody, isFinished, kindLabel, ledgerInputProblem, listImports, modeLabel, num, startErrorText, startImport, statusNote, statusView, strList, text,
  type ImportJob, type ImportKind, type ImportMode, type ImportReport,
} from "@/lib/expense-import";
import { yen } from "@/lib/expense";

export default function ImportPage() {
  return <AppShell>{(me) => (isAdminRole(me.user.roles) ? <Import /> : <AdminOnly />)}</AppShell>;
}

const when = (s: string | null) => (s ? s.slice(0, 16).replace("T", " ") : "—");
const errText = (e: unknown) => startErrorText(e as { status?: number; code?: string }) ?? describe(e);

function Import() {
  const toast = useToast();
  const [file, setFile] = useState<{ name: string; csv: string } | null>(null);
  const [fileError, setFileError] = useState("");
  const [year, setYear] = useState(DEFAULT_YEAR);
  const [skipBlank, setSkipBlank] = useState(true);
  const [expect, setExpect] = useState(DEFAULT_EXPECT_YEN);
  const [mode, setMode] = useState<ImportMode>("dry_run");
  const [error, setError] = useState("");
  const [job, setJob] = useState<ImportJob | null>(null);
  const [starting, setStarting] = useState(false);
  const [history, setHistory] = useState<ImportJob[] | null>(null);
  const [version, setVersion] = useState(0);
  const running = starting || (job !== null && !isFinished(job.status));
  const jobId = job?.id ?? "";
  const jobRunning = job !== null && !isFinished(job.status);

  useEffect(() => {
    let alive = true;
    listImports().then((d) => alive && setHistory(d.items ?? [])).catch(() => alive && setHistory((h) => h ?? []));
    return () => {
      alive = false;
    };
  }, [version]);

  // 実行中のジョブを1秒ごとに確認する。終わったら止めて、履歴を読み直す
  const lastStatus = useRef("");
  useEffect(() => {
    if (!jobId || !jobRunning) return;
    let alive = true;
    const t = setInterval(() => {
      getImport(jobId).then((j) => {
        if (!alive) return;
        setJob(j);
        if (isFinished(j.status) && lastStatus.current !== j.status) {
          lastStatus.current = j.status;
          setVersion((v) => v + 1);
          if (j.status === "done") toast("success", `${kindLabel(j.kind)}が完了しました。`);
        }
      }).catch((e) => alive && setError(describe(e)));
    }, 1000);
    return () => {
      alive = false;
      clearInterval(t);
    };
  }, [jobId, jobRunning, toast]);

  async function pick(f: File | undefined) {
    setFileError("");
    setFile(null);
    if (!f) return;
    const p = fileProblem(f.size);
    if (p) return setFileError(p);
    try {
      setFile({ name: f.name, csv: await f.text() });
    } catch {
      setFileError("ファイルを読み込めませんでした。");
    }
  }

  async function start(body: { kind: ImportKind } & Record<string, unknown>) {
    if (running) return;
    setStarting(true);
    setError("");
    try {
      const r = await startImport(body);
      lastStatus.current = "";
      setJob({ id: r.id, kind: body.kind, mode: String(body.mode), status: r.status, report: null, startedAt: new Date().toISOString(), finishedAt: null });
    } catch (e) {
      setError(errText(e));
    } finally {
      setStarting(false);
    }
  }

  function runLedger() {
    const p = ledgerInputProblem(file?.csv ?? "", year, expect);
    if (p) return setError(p);
    void start(importBody({ csv: file!.csv, year, skipBlankStatus: skipBlank, expect, mode }));
  }

  return (
    <main className="page wide">
      <h1>取り込み</h1>
      <ExpenseNav admin />
      <p className="lead">支出管理シートの台帳（CSV）と、商品情報・商品画像を取り込みます。<strong>元のシートには何も書き込みません。</strong>「確認だけ」は最後まで実行して巻き戻すので、何も変わりません。同じものを何度実行しても重複しません。</p>
      {error && <Notice kind="error">{error}</Notice>}

      <section className="panel" aria-labelledby="im-ledger">
        <h2 id="im-ledger">台帳（支出管理シートのCSV）</h2>
        <div className="field">
          <label htmlFor="im-file">CSVファイル（3MiBまで）</label>
          <input id="im-file" className="input" type="file" accept=".csv,text/csv" disabled={running} onChange={(e) => void pick(e.target.files?.[0])} />
          {file && <p className="hint" data-testid="import-file">{file.name} を読み込みました（{file.csv.length.toLocaleString("ja-JP")}文字）。</p>}
          {fileError && <Notice kind="error">{fileError}</Notice>}
        </div>
        <TextField label="年度名（購入日が無い行に使います）" value={year} onChange={setYear} disabled={running} />
        <TextField label="期待する購入済額（円。合計が違うと保留にします。空欄なら照合しません）" inputMode="numeric" value={expect} onChange={setExpect} disabled={running} />
        <Checkbox label="購入状況が空の行を除く" checked={skipBlank} onChange={setSkipBlank} disabled={running} />
        <SegmentedControl<ImportMode> label="方式" value={mode} onChange={setMode} options={[{ value: "dry_run", label: "確認だけ(dry_run)" }, { value: "auto", label: "自動(auto)" }]} />
        <p className="hint">{mode === "dry_run" ? "何も書き込まず、取り込んだ場合の結果だけを報告します。" : "確認を行い、重大な問題が無ければそのまま反映します。問題があれば反映せず「保留」にします。"}</p>
        <div className="expense-actions">
          <Button fullWidth={false} disabled={running} onClick={runLedger} data-testid="run-ledger">{running ? "実行中…" : mode === "dry_run" ? "確認する" : "取り込む"}</Button>
        </div>
      </section>

      <section className="panel" aria-labelledby="im-enrich">
        <h2 id="im-enrich">商品情報の補完</h2>
        <p className="hint">調査済みの商品情報（正式名称・型番・画像など）を、申請・物品・デジタルアセットに反映します。</p>
        <div className="expense-actions">
          <Button variant="default" fullWidth={false} disabled={running} onClick={() => void start({ kind: "enrichment", mode: "dry_run" })} data-testid="run-enrich-dry">確認だけ</Button>
          <Button fullWidth={false} disabled={running} onClick={() => void start({ kind: "enrichment", mode: "auto" })} data-testid="run-enrich-auto">補完する（自動）</Button>
        </div>
      </section>

      <section className="panel" aria-labelledby="im-images">
        <h2 id="im-images">商品画像の補完（Web検索）</h2>
        <p className="hint">画像のあるものは変更しません。AIの月額予算（ぬると合算）を使います。1回25件まで、続きは再実行してください。</p>
        <div className="expense-actions">
          <Button variant="default" fullWidth={false} disabled={running} onClick={() => void start({ kind: "item_images", mode: "dry_run" })} data-testid="run-images-dry">確認だけ（AIは使いません）</Button>
          <Button fullWidth={false} disabled={running} onClick={() => void start({ kind: "item_images", mode: "auto" })} data-testid="run-images-auto">画像を探す（自動）</Button>
        </div>
      </section>

      {job && (
        <section className="panel" aria-labelledby="im-result" data-testid="import-result" aria-live="polite">
          <h2 id="im-result">実行の結果</h2>
          <JobView job={job} />
        </section>
      )}

      <section className="panel" aria-labelledby="im-hist">
        <h2 id="im-hist">過去の実行</h2>
        {history === null ? <Loading /> : history.length === 0 ? <EmptyState title="まだ実行していません" /> : (
          <ul className="items" data-testid="import-history">
            {history.map((j) => (
              <li key={j.id} className="item expense-card" data-job={j.id}>
                <details className="grow">
                  <summary>
                    <span className="expense-title">{kindLabel(j.kind)}（{modeLabel(j.mode)}） <StatusBadge status={j.status} /></span>{" "}
                    <span className="user-id">{when(j.startedAt)} 開始 ・ {when(j.finishedAt)} 終了</span>
                  </summary>
                  <JobView job={j} compact />
                </details>
              </li>
            ))}
          </ul>
        )}
      </section>
      <p><Link href="/expense/admin/buyers">購入者の紐付けと未精算の一覧へ</Link></p>
    </main>
  );
}

function StatusBadge({ status }: { status: string }) {
  const v = statusView(status);
  return <Badge tone={v.tone} icon={v.icon}>{v.label}</Badge>;
}

function JobView({ job, compact }: { job: ImportJob; compact?: boolean }) {
  const note = statusNote(job);
  return (
    <div data-testid="job-view" data-status={job.status}>
      {!compact && <p className="expense-title">{kindLabel(job.kind)}（{modeLabel(job.mode)}） <StatusBadge status={job.status} /></p>}
      {job.status === "running" ? <Loading /> : null}
      {note && <p data-testid="job-note"><strong>{note}</strong></p>}
      {job.report && <Report job={job} r={job.report} />}
    </div>
  );
}

function Problems({ r, held }: { r: ImportReport; held: boolean }) {
  const list = strList(r, "problemList");
  const n = num(r, "problems") ?? list.length;
  if (n === 0 && list.length === 0) return null;
  return (
    <div className={held ? "notice-inline" : undefined} data-testid="problem-list" role={held ? "alert" : undefined}>
      <p><strong>問題 {n}件{held ? "（反映していません）" : ""}</strong></p>
      <ul>{list.map((p, i) => <li key={i}>{p}</li>)}</ul>
    </div>
  );
}

function Stat({ label, value }: { label: string; value: string | number | null }) {
  if (value === null) return null;
  return <div><dt>{label}</dt><dd>{value}</dd></div>;
}
const n0 = (v: number | null) => (v === null ? null : v.toLocaleString("ja-JP"));
const y0 = (v: number | null) => (v === null ? null : yen(v));

function Report({ job, r }: { job: ImportJob; r: ImportReport }) {
  const held = job.status === "held";
  const notes = strList(r, "notes");
  return (
    <div data-testid="report">
      <Problems r={r} held={held} />
      {job.kind === "ledger" && <LedgerStats r={r} />}
      {job.kind === "enrichment" && (
        <dl className="approval-grid">
          <Stat label="反映" value={r.applied === true ? "した" : "していない"} />
          <Stat label="対象の件数" value={n0(num(r, "entries"))} />
          <Stat label="更新した申請" value={n0(num(r, "requestsUpdated"))} />
          <Stat label="作成した物品" value={n0(num(r, "inventoryCreated"))} />
          <Stat label="追加した物品の数量" value={n0(num(r, "inventoryAdded"))} />
          <Stat label="作成したデジタルアセット" value={n0(num(r, "assetsCreated"))} />
          <Stat label="保存した画像" value={n0(num(r, "imagesStored"))} />
          <Stat label="取得に失敗した画像" value={n0(num(r, "imagesFailed"))} />
        </dl>
      )}
      {job.kind === "item_images" && <ImageStats r={r} />}
      {notes.length > 0 && <ul className="hint" data-testid="report-notes">{notes.map((p, i) => <li key={i}>{p}</li>)}</ul>}
    </div>
  );
}

function LedgerStats({ r }: { r: ImportReport }) {
  const status = countMap(r, "byStatus");
  const flags = countMap(r, "flagCounts");
  const blanks = blankLines(r);
  return (
    <>
      <dl className="approval-grid">
        <Stat label="反映" value={r.applied === true ? "した" : "していない"} />
        <Stat label="取り込む候補" value={n0(num(r, "candidates"))} />
        <Stat label="新しく作る" value={n0(num(r, "created"))} />
        <Stat label="取り込み済みで飛ばす" value={n0(num(r, "skipped"))} />
        <Stat label="購入済額" value={y0(num(r, "purchasedYen"))} />
        <Stat label="購入予定額" value={y0(num(r, "scheduledYen"))} />
        <Stat label="未精算額" value={y0(num(r, "unsettledYen"))} />
        <Stat label="未紐付けの購入者" value={num(r, "unlinkedBuyers") === null ? null : `${num(r, "unlinkedBuyers")}人`} />
      </dl>
      {status.length > 0 && <p className="user-id" data-testid="by-status">状態別: {status.map(([k, v]) => `${k} ${v}件`).join(" ・ ")}</p>}
      {flags.length > 0 && <p className="user-id" data-testid="flag-counts">要確認の印: {flags.map(([k, v]) => `${k} ${v}件`).join(" ・ ")}</p>}
      {blanks.length > 0 && <p className="user-id">購入状況が空で除いた行（{blanks.length}行）: {blanks.slice(0, 30).join("・")}{blanks.length > 30 ? " ほか" : ""}</p>}
      {num(r, "unlinkedBuyers") ? <p className="hint">購入者は <Link href="/expense/admin/buyers">購入者の紐付け</Link> で紐付けます。</p> : null}
    </>
  );
}

function ImageStats({ r }: { r: ImportReport }) {
  const targets = strList(r, "targets");
  const stopped = text(r, "stopped");
  return (
    <>
      <dl className="approval-grid">
        <Stat label="画像の無い物品" value={n0(num(r, "itemsWithoutImage"))} />
        <Stat label="画像の無いデジタルアセット" value={n0(num(r, "assetsWithoutImage"))} />
        <Stat label="保存した画像" value={n0(num(r, "stored"))} />
        <Stat label="見つからなかった" value={n0(num(r, "notFound"))} />
        <Stat label="取得に失敗した" value={n0(num(r, "failed"))} />
        <Stat label="AIの呼び出し回数" value={n0(num(r, "aiCalls"))} />
      </dl>
      {stopped && <p className="notice-inline" data-testid="image-stopped"><strong>途中で止まりました:</strong> {stopped}</p>}
      {targets.length > 0 && <p className="user-id" data-testid="image-targets">対象: {targets.join("・")}</p>}
    </>
  );
}
