"use client";

import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { AdminOnly, ExpenseNav, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import Dialog from "@/components/ui/Dialog";
import Select from "@/components/ui/Select";
import { Loading } from "@/components/ui/States";
import TextField from "@/components/ui/TextField";
import Textarea from "@/components/ui/Textarea";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import {
  PROJECT_KINDS, PROJECT_STATUSES, createRule, createYear, getMeta, getSummary, projectKindLabel, projectStatusLabel, putBudget, updateProject, updateRule, yen,
  type Meta, type Project, type Rule,
} from "@/lib/expense";

export default function SettingsPage() {
  return <AppShell>{(me) => (isAdminRole(me.user.roles) ? <Settings /> : <AdminOnly />)}</AppShell>;
}

const toKeywords = (s: string) => s.split(/[,、\n]/).map((x) => x.trim()).filter(Boolean);
const toNum = (s: string) => (s.trim() === "" ? 0 : Math.trunc(Number(s)));
const KIND_LABEL: Record<string, string> = { confirm: "申請者の確認項目", ai_hint: "注意喚起（キーワード）", info: "要確認の記録" };

function Settings() {
  const toast = useToast();
  const [meta, setMeta] = useState<Meta | null>(null);
  const [error, setError] = useState("");
  const [version, setVersion] = useState(0);
  useEffect(() => {
    let alive = true;
    getMeta().then((m) => alive && setMeta(m)).catch((e) => alive && setError(describe(e)));
    return () => {
      alive = false;
    };
  }, [version]);

  const run = async (f: () => Promise<string>) => {
    setError("");
    try {
      toast("success", await f());
      setVersion((v) => v + 1);
    } catch (e) {
      setError(describe(e));
    }
  };

  return (
    <main className="page wide">
      <h1>会計の設定</h1>
      <ExpenseNav admin />
      <p className="lead">年度と予算、作品・イベント、規則を管理します。Discordの通知先は <Button variant="default" fullWidth={false} href="/admin/notifications">通知の設定</Button> で決めます。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {!meta ? <Loading /> : (
        <>
          <YearBudget meta={meta} run={run} onError={setError} />
          <Projects projects={meta.projects} run={run} />
          <Rules rules={meta.rules} run={run} />
        </>
      )}
    </main>
  );
}

type Run = (f: () => Promise<string>) => Promise<void>;

function YearBudget({ meta, run, onError }: { meta: Meta; run: Run; onError: (m: string) => void }) {
  const [y, setY] = useState({ label: "", startsOn: "", endsOn: "", budget: "" });
  const [year, setYear] = useState(meta.years[meta.years.length - 1]?.id ?? "");
  const [budget, setBudget] = useState<{ total: string; alloc: Record<string, string> } | null>(null);

  useEffect(() => {
    if (!year) return;
    let alive = true;
    getSummary(year).then((s) => {
      if (!alive) return;
      const alloc: Record<string, string> = {};
      for (const c of meta.categories) alloc[c.id] = String(s.byCategory.find((b) => b.id === c.id)?.budgetYen ?? 0);
      setBudget({ total: String(s.budgetYen), alloc });
    }).catch((e) => alive && onError(describe(e)));
    return () => {
      alive = false;
    };
  }, [year, meta.categories, onError]);

  const allocSum = year && budget ? Object.values(budget.alloc).reduce((a, v) => a + toNum(v), 0) : 0;
  return (
    <section className="panel" aria-labelledby="y-title">
      <h2 id="y-title">年度と予算</h2>
      <h3>年度を作る</h3>
      <form onSubmit={(e) => { e.preventDefault(); void run(async () => { const r = await createYear({ label: y.label.trim(), startsOn: y.startsOn, endsOn: y.endsOn, budgetYen: toNum(y.budget) }); setYear(r.id); setY({ label: "", startsOn: "", endsOn: "", budget: "" }); return `${r.label} を作りました。`; }); }}>
        <div className="field"><TextField id="y-label" label="年度の名前（例: 2026年度）" required maxLength={40} value={y.label} onChange={(v: string) => setY({ ...y, label: v })} /></div>
        <div className="expense-amounts">
          <div className="field"><label htmlFor="y-start">開始日</label><input id="y-start" className="input" type="date" required value={y.startsOn} onChange={(e) => setY({ ...y, startsOn: e.target.value })} /></div>
          <div className="field"><label htmlFor="y-end">終了日</label><input id="y-end" className="input" type="date" required value={y.endsOn} onChange={(e) => setY({ ...y, endsOn: e.target.value })} /></div>
          <div className="field"><label htmlFor="y-budget">使用可能額（円）</label><input id="y-budget" className="input" type="number" inputMode="numeric" min={0} required value={y.budget} onChange={(e) => setY({ ...y, budget: e.target.value })} /></div>
        </div>
        <Button type="submit" fullWidth={false} disabled={!y.label.trim() || !y.startsOn || !y.endsOn}>年度を作る</Button>
      </form>

      {meta.years.length > 0 && (
        <>
          <h3>予算枠を設定する</h3>
          <Select id="y-pick" label="年度" value={year} onChange={setYear}>
            {meta.years.map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}
          </Select>
          {year && budget && (
            <form onSubmit={(e) => { e.preventDefault(); void run(async () => { await putBudget(year, { budgetYen: toNum(budget.total), allocations: meta.categories.map((c) => ({ categoryId: c.id, amountYen: toNum(budget.alloc[c.id] ?? "0") })).filter((a) => a.amountYen > 0) }); return "予算を保存しました。"; }); }}>
              <div className="field"><label htmlFor="b-total">使用可能額（円）</label><input id="b-total" className="input" type="number" inputMode="numeric" min={0} value={budget.total} onChange={(e) => setBudget({ ...budget, total: e.target.value })} /></div>
              <div className="expense-amounts">
                {meta.categories.map((c) => (
                  <div className="field" key={c.id}><label htmlFor={`b-${c.id}`}>{c.name}（円）</label><input id={`b-${c.id}`} className="input" type="number" inputMode="numeric" min={0} value={budget.alloc[c.id] ?? "0"} onChange={(e) => setBudget({ ...budget, alloc: { ...budget.alloc, [c.id]: e.target.value } })} /></div>
                ))}
              </div>
              <p className="hint" data-testid="alloc-note">カテゴリ別の合計 {yen(allocSum)}。未配分は {yen(toNum(budget.total) - allocSum)} です（{allocSum > toNum(budget.total) ? "カテゴリ別の合計が使用可能額を超えています" : "マイナスでなければ問題ありません"}）。</p>
              <Button type="submit" fullWidth={false}>予算を保存する</Button>
            </form>
          )}
        </>
      )}
    </section>
  );
}

function Projects({ projects, run }: { projects: Project[]; run: Run }) {
  const [e, setE] = useState<Project | null>(null);
  return (
    <section className="panel" aria-labelledby="p-title">
      <h2 id="p-title">作品・イベント</h2>
      <p className="hint">支出の紐付け先です。メンバーが申請のときに登録することもできます。</p>
      {projects.length === 0 ? <p className="hint">まだ登録されていません。</p> : (
        <ul className="items">
          {projects.map((p) => (
            <li className="item" key={p.id} data-name={p.name}>
              <div className="grow"><strong>{p.name}</strong><div className="user-id">{projectKindLabel(p.kind)} ・ {projectStatusLabel(p.status)}</div></div>
              <Button variant="default" fullWidth={false} onClick={() => setE({ ...p })}>編集</Button>
            </li>
          ))}
        </ul>
      )}
      <Dialog open={e !== null} title="作品・イベントを編集する" onClose={() => setE(null)}
        actions={<Button fullWidth={false} disabled={!e?.name.trim()} onClick={() => { const x = e!; setE(null); void run(async () => { await updateProject(x.id, { name: x.name.trim(), kind: x.kind, status: x.status }); return "保存しました。"; }); }}>保存する</Button>}>
        {e && (
          <div>
            <div className="field"><TextField id="pe-name" label="名前" maxLength={80} value={e.name} onChange={(v: string) => setE({ ...e, name: v })} /></div>
            <Select id="pe-kind" label="種類" value={e.kind} onChange={(v) => setE({ ...e, kind: v as Project["kind"] })}>{PROJECT_KINDS.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}</Select>
            <Select id="pe-status" label="状態" value={e.status} onChange={(v) => setE({ ...e, status: v as Project["status"] })}>{PROJECT_STATUSES.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}</Select>
          </div>
        )}
      </Dialog>
    </section>
  );
}

type RuleEdit = { id?: string; name: string; description: string; kind: string; keywords: string };

function Rules({ rules, run }: { rules: Rule[]; run: Run }) {
  const [e, setE] = useState<RuleEdit | null>(null);
  return (
    <section className="panel" aria-labelledby="r-title">
      <h2 id="r-title">会計の規則</h2>
      <p className="hint">申請フォームに表示されます。注意喚起のキーワードに当たる申請には「確認してください」と出ますが、申請は止まりません。</p>
      <ul className="items">
        {rules.map((r) => (
          <li className="item" key={r.id} data-name={r.name}>
            <div className="grow">
              <strong>{r.name}</strong> <Badge tone="neutral">{KIND_LABEL[r.kind] ?? r.kind}</Badge>
              <p className="hint">{r.description}</p>
              {r.keywords.length > 0 && <p className="user-id">キーワード: {r.keywords.join("、")}</p>}
            </div>
            <div className="expense-actions">
              <Button variant="default" fullWidth={false} onClick={() => setE({ id: r.id, name: r.name, description: r.description, kind: r.kind, keywords: r.keywords.join("、") })}>編集</Button>
              <Button variant="danger" fullWidth={false} onClick={() => void run(async () => { await updateRule(r.id, { name: r.name, description: r.description, keywords: r.keywords, active: false }); return `「${r.name}」を無効にしました。`; })}>無効にする</Button>
            </div>
          </li>
        ))}
      </ul>
      <Button variant="default" fullWidth={false} onClick={() => setE({ name: "", description: "", kind: "ai_hint", keywords: "" })}>規則を追加する</Button>
      <Dialog open={e !== null} title={e?.id ? "規則を編集する" : "規則を追加する"} onClose={() => setE(null)}
        actions={<Button fullWidth={false} disabled={!e?.name.trim()} onClick={() => { const x = e!; setE(null); void run(async () => { const kw = toKeywords(x.keywords); if (x.id) await updateRule(x.id, { name: x.name.trim(), description: x.description.trim(), keywords: kw, active: true }); else await createRule({ name: x.name.trim(), description: x.description.trim(), kind: x.kind, keywords: kw }); return "保存しました。"; }); }}>保存する</Button>}>
        {e && (
          <div>
            <div className="field"><TextField id="re-name" label="名前（必須）" maxLength={80} value={e.name} onChange={(v: string) => setE({ ...e, name: v })} /></div>
            <Textarea id="re-desc" label="説明" rows={3} maxLength={500} value={e.description} onChange={(v) => setE({ ...e, description: v })} />
            {!e.id && <Select id="re-kind" label="種類" value={e.kind} onChange={(v) => setE({ ...e, kind: v })}>{Object.entries(KIND_LABEL).map(([k, l]) => <option key={k} value={k}>{l}</option>)}</Select>}
            <Textarea id="re-kw" label="注意喚起のキーワード（「、」区切り。件名・理由に含まれると注意を出します）" rows={2} value={e.keywords} onChange={(v) => setE({ ...e, keywords: v })} />
          </div>
        )}
      </Dialog>
    </section>
  );
}
