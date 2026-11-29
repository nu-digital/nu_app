"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useMemo, useState } from "react";

import AssistPanel from "@/components/expense/AssistPanel";
import { saveImageWithMessage } from "@/components/expense/RequestImage";
import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Dialog from "@/components/ui/Dialog";
import Select from "@/components/ui/Select";
import TextField from "@/components/ui/TextField";
import Textarea from "@/components/ui/Textarea";
import { useToast } from "@/components/ui/Toast";
import { createContent, describe } from "@/lib/api";
import type { AssistProduct } from "@/lib/assets";
import {
  KINDS, PURPOSES, PROJECT_KINDS, createProject, suggestSlug, createRequest, getMeta, hintTexts, matchHints, productErrorText, needsProject, previewTotal, productImageUrl, readProduct, transition, updateRequest, yen,
  type ExpenseRequest, type Kind, type Meta, type Project, type PurposeKind, type RequestInput,
} from "@/lib/expense";

type Form = { kind: Kind; purposeKind: PurposeKind; categoryId: string; projectId: string; title: string; vendor: string; url: string; quantity: string; unit: string; shipping: string; discount: string; reason: string; receiptConfirmed: boolean };

const EMPTY: Form = { kind: "purchase", purposeKind: "work", categoryId: "", projectId: "", title: "", vendor: "", url: "", quantity: "1", unit: "", shipping: "0", discount: "0", reason: "", receiptConfirmed: false };
/** フォームの項目 → API（ぬるの変更の項目名） */
const API_KEY: Record<string, string> = { quantity: "quantity", unit: "unitPriceYen", shipping: "shippingYen", discount: "discountYen" };
const num = (s: string) => (s.trim() === "" ? 0 : Math.trunc(Number(s)));
const fromRequest = (r: ExpenseRequest): Form => ({
  kind: r.kind, purposeKind: r.purposeKind, categoryId: r.categoryId, projectId: r.projectId, title: r.title, vendor: r.vendor, url: r.url, quantity: String(r.quantity),
  unit: String(r.unitPriceYen), shipping: String(r.shippingYen), discount: String(r.discountYen), reason: r.reason, receiptConfirmed: r.receiptConfirmed,
});

/** 申請フォーム（新規・編集）。保存＝下書き、「申請する」＝保存して申請。合計は目安で、保存される値はサーバーが計算する。 */
export default function RequestForm({ existing }: { existing?: ExpenseRequest }) {
  const router = useRouter();
  const toast = useToast();
  const [meta, setMeta] = useState<Meta | null>(null);
  const [f, setF] = useState<Form>(existing ? fromRequest(existing) : EMPTY);
  const [savedId, setSavedId] = useState(existing?.id ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [read, setRead] = useState<{ state: "idle" | "busy" | "done" | "failed"; filled: string[]; hints: string[]; image: string; error: string }>({ state: "idle", filled: [], hints: [], image: "", error: "" });
  const [imageSaved, setImageSaved] = useState(false);
  const [changed, setChanged] = useState<string[]>([]);
  const [product, setProduct] = useState<AssistProduct | null>(null);
  const [np, setNp] = useState<{ name: string; kind: Project["kind"]; draft: boolean; slug: string } | null>(null);

  useEffect(() => {
    let alive = true;
    getMeta().then((m) => alive && setMeta(m)).catch((e) => alive && setError(describe(e)));
    return () => {
      alive = false;
    };
  }, []);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => {
    setF((c) => ({ ...c, [k]: v }));
    setChanged((c) => (c.length ? c.filter((x) => x !== (API_KEY[k] ?? k)) : c)); // 自分で直したら、ぬるの変更の強調を外す
  };
  const chg = (k: string) => (changed.includes(k) ? "chg" : undefined);
  const total = previewTotal(Math.max(1, num(f.quantity)), num(f.unit), num(f.shipping), num(f.discount));
  // 新規のときは、カテゴリの初期値として「物品」（なければ先頭）を選んでおく
  const categoryId = f.categoryId || (meta?.categories.find((x) => x.name === "物品")?.id ?? meta?.categories[0]?.id ?? "");
  const rules = useMemo(() => meta?.rules ?? [], [meta]);
  const confirmRules = rules.filter((r) => r.kind === "confirm");
  const hintRules = rules.filter((r) => r.kind !== "confirm");
  const matched = useMemo(() => matchHints(rules, `${f.title} ${f.reason} ${f.vendor}`), [rules, f.title, f.reason, f.vendor]);
  const projects = (meta?.projects ?? []).filter((p) => p.status !== "done" || p.id === f.projectId);
  const requireProject = needsProject(f.purposeKind);

  const toInput = (): RequestInput => ({
    kind: f.kind, purposeKind: f.purposeKind, categoryId, projectId: f.projectId, title: f.title.trim(), vendor: f.vendor.trim(), url: f.kind === "purchase" ? f.url.trim() : "",
    quantity: Math.max(1, num(f.quantity)), unitPriceYen: num(f.unit), shippingYen: num(f.shipping), discountYen: num(f.discount), reason: f.reason.trim(), receiptConfirmed: f.receiptConfirmed,
  });
  const missing = (): string | null => {
    if (!f.title.trim()) return "件名を入力してください。";
    if (!categoryId) return "カテゴリを選んでください。";
    if (requireProject && !f.projectId) return "作品制作・イベントの申請は、対象の作品・イベントを選んでください。";
    if (!f.reason.trim()) return "購入理由を入力してください。";
    if (!f.receiptConfirmed) return "領収書が発行されることを確認してチェックを入れてください。";
    return null;
  };

  async function save(): Promise<ExpenseRequest | null> {
    const input = toInput();
    const r = savedId ? await updateRequest(savedId, input) : await createRequest(input);
    setSavedId(r.id);
    return r;
  }
  /** ぬるに相談する前に、今の入力を下書きとして保存して、申請IDを得る */
  async function ensureSaved(): Promise<string> {
    const r = await save();
    if (!r) throw new Error("下書きを保存できませんでした。");
    return r.id;
  }
  function onAssistDraft(d: ExpenseRequest, keys: string[]) {
    setF(fromRequest(d));
    setChanged(keys);
  }
  async function onSaveDraft() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const r = await save();
      toast("success", "下書きを保存しました。");
      if (r) router.replace(`/expense/requests/${r.id}`);
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }
  async function onSubmit() {
    if (busy) return;
    const m = missing();
    if (m) return setError(m);
    setBusy(true);
    setError("");
    let saved = Boolean(savedId);
    try {
      const r = await save();
      if (!r) return;
      saved = true;
      await transition(r.id, { to: "submitted" });
      toast("success", "申請しました。承認されるまでお待ちください。");
      router.replace(`/expense/requests/${r.id}`);
    } catch (e) {
      setError(`${describe(e)}${saved ? "（入力した内容は下書きとして保存されています）" : ""}`);
    } finally {
      setBusy(false);
    }
  }
  /** 読み取った商品画像を、申請（下書き）の商品画像として保存する。ぬると同じく、先に下書きを保存して申請IDを得る */
  async function onSaveImage() {
    if (busy || !read.image) return;
    setBusy(true);
    setError("");
    try {
      const id = await ensureSaved();
      await saveImageWithMessage(id, { sourceUrl: read.image, pageUrl: f.url.trim() || undefined });
      setImageSaved(true);
      toast("success", "商品画像を保存しました。");
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }
  async function onRead() {
    if (!f.url.trim() || read.state === "busy") return;
    setImageSaved(false);
    setRead({ state: "busy", filled: [], hints: [], image: "", error: "" });
    try {
      const { product: p, hints, finalUrl } = await readProduct(f.url.trim());
      setProduct(p ? { title: p.title, siteName: p.siteName, brand: p.brand, description: p.description, priceRaw: p.priceRaw, currency: p.currency, url: finalUrl || f.url.trim() } : null);
      const filled: string[] = [];
      setF((c) => {
        const n = { ...c };
        if (p?.title) { n.title = p.title; filled.push("件名"); }
        const vendor = p?.siteName || p?.brand;
        if (vendor) { n.vendor = vendor; filled.push("購入先"); }
        // 外貨・価格なしは priceYen が null。推測せず反映しない
        if (typeof p?.priceYen === "number" && p.priceYen > 0) { n.unit = String(p.priceYen); filled.push("単価"); }
        return n;
      });
      if (p?.imageUrl) filled.push("画像");
      setRead({ state: filled.length > 0 ? "done" : "failed", filled, hints: hintTexts(hints), image: p?.imageUrl ?? "", error: filled.length > 0 ? "" : productErrorText(null) });
    } catch (e) {
      setRead({ state: "failed", filled: [], hints: [], image: "", error: productErrorText(e) });
    }
  }
  async function onNewProject() {
    if (!np || !np.name.trim()) return;
    try {
      let contentId: string | undefined;
      if (np.draft && np.kind !== "other") {
        // 記事・作品の下書き（公式サイトには公開されない）。作品は「作品」、イベントは「ブログ記事」の下書き
        try {
          const c = await createContent({ type: np.kind === "work" ? "project" : "article", section: np.kind === "work" ? "project" : "blog", slug: np.slug.trim(), title: np.name.trim(), markdown: "" });
          contentId = c.id;
        } catch (e) {
          setError(`${describe(e)}（作品・イベントはまだ登録していません。URL用の名前を直して、もう一度登録してください）`);
          return;
        }
      }
      const p = await createProject({ name: np.name.trim(), kind: np.kind, ...(contentId ? { contentId } : {}) });
      setMeta((m) => (m ? { ...m, projects: [...m.projects, p] } : m));
      set("projectId", p.id);
      setNp(null);
      toast("success", contentId ? `「${p.name}」を登録し、記事・作品の下書きも作りました。` : `「${p.name}」を登録しました。`);
    } catch (e) {
      setError(describe(e));
      setNp(null);
    }
  }

  return (
    <div className="expense-with-assist">
    <form className="expense-form" onSubmit={(e) => { e.preventDefault(); void onSubmit(); }} noValidate>
      {error && <Notice kind="error">{error}</Notice>}

      <section className="panel" aria-labelledby="f-what">
        <h2 id="f-what">何のための支出ですか</h2>
        <Select id="f-kind" label="種類" value={f.kind} onChange={(v) => set("kind", v as Kind)}>
          {KINDS.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}
        </Select>
        <div className={`field ${chg("purposeKind") ?? ""}`} role="group" aria-labelledby="f-purpose-l">
          <span className="label" id="f-purpose-l">目的</span>
          <div className="chips">
            {PURPOSES.map((p) => (
              <button key={p.value} type="button" className="chip" aria-pressed={f.purposeKind === p.value} onClick={() => setF((c) => ({ ...c, purposeKind: p.value, projectId: needsProject(p.value) ? c.projectId : "" }))}>{p.label}</button>
            ))}
          </div>
          <p className="hint">{PURPOSES.find((p) => p.value === f.purposeKind)?.hint}。予算は「作品・イベント」のために使います。</p>
        </div>
        {(requireProject || f.projectId) && (
          <div className={`field ${chg("projectId") ?? ""}`}>
            <Select id="f-project" label={requireProject ? "作品・イベント（必須）" : "作品・イベント（任意）"} value={f.projectId} onChange={(v) => set("projectId", v)}>
              <option value="">選んでください</option>
              {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </Select>
            <Button variant="default" fullWidth={false} onClick={() => setNp({ name: "", kind: f.purposeKind === "event" ? "event" : "work", draft: true, slug: suggestSlug(f.purposeKind === "event" ? "event" : "work") })}>ない場合は新しく登録する</Button>
            {f.projectId && <Link className="hint" href={`/projects/${f.projectId}`} target="_blank">選んだ作品・イベントの詳細（購入品・アセット・支出）を見る</Link>}
          </div>
        )}
        <div className={chg("categoryId")}>
          <Select id="f-cat" label="カテゴリ" value={categoryId} onChange={(v) => set("categoryId", v)}>
            {(meta?.categories ?? []).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </Select>
        </div>
      </section>

      <section className="panel" aria-labelledby="f-item">
        <h2 id="f-item">買うもの</h2>
        {f.kind === "purchase" && (
          <div className={`field ${chg("url") ?? ""}`}>
            <label htmlFor="f-url">商品のURL（あれば）</label>
            <div className="input-row">
              <input id="f-url" className="input" type="url" inputMode="url" maxLength={2000} placeholder="https://" value={f.url} onChange={(e) => set("url", e.target.value)} />
              <Button variant="default" fullWidth={false} disabled={!f.url.trim() || read.state === "busy"} onClick={() => void onRead()}>{read.state === "busy" ? "読み取っています…" : "読み取る"}</Button>
            </div>
            <p className="hint">URLから件名・購入先・単価を読み取れます。読み取れなかった項目は手で入力してください。</p>
            <div aria-live="polite">
              {read.state === "done" && <p className="hint" data-testid="read-done">読み取れた項目: {read.filled.join("・")}。内容を確認してください。読み取れなかった項目は空のままです。</p>}
              {read.state === "failed" && <p className="hint" data-testid="read-failed">{read.error}</p>}
              {read.hints.length > 0 && (
                <ul className="expense-hints" aria-label="規則の注意">{read.hints.map((h, i) => <li key={i}><strong>確認してください</strong> {h}</li>)}</ul>
              )}
            </div>
            {read.image && (
              // eslint-disable-next-line @next/next/no-img-element
              <img className="expense-product-img" src={productImageUrl(read.image)} alt="読み取った商品の画像" width={160} height={160} />
            )}
            {read.image && (
              <div className="expense-actions" data-testid="save-read-image">
                <Button variant="default" fullWidth={false} disabled={busy || imageSaved} onClick={() => void onSaveImage()}>{imageSaved ? "商品画像を保存しました" : "この画像を申請に保存する"}</Button>
                <p className="hint">サーバーに保存したコピーを、申請の商品画像にします（下書きとして保存されます）。権利者から求められたら削除します。</p>
              </div>
            )}
          </div>
        )}
        <div className={`field ${chg("title") ?? ""}`}><TextField id="f-title" label="件名（必須）" maxLength={200} value={f.title} onChange={(v: string) => set("title", v)} /></div>
        {f.kind === "purchase" && <div className={`field ${chg("vendor") ?? ""}`}><TextField id="f-vendor" label="購入先" maxLength={200} value={f.vendor} onChange={(v: string) => set("vendor", v)} /></div>}
        <div className="expense-amounts">
          <NumField changed={changed.includes("quantity")} id="f-qty" label="数量" value={f.quantity} min={1} max={10000} onChange={(v) => set("quantity", v)} />
          <NumField changed={changed.includes("unitPriceYen")} id="f-unit" label="単価（円）" value={f.unit} min={0} onChange={(v) => set("unit", v)} />
          <NumField changed={changed.includes("shippingYen")} id="f-ship" label="送料（円）" value={f.shipping} min={0} onChange={(v) => set("shipping", v)} />
          <NumField changed={changed.includes("discountYen")} id="f-disc" label="割引（円）" value={f.discount} min={0} onChange={(v) => set("discount", v)} />
        </div>
        <p className="expense-total" data-testid="total-preview">合計の目安 <strong>{yen(total)}</strong> <span className="hint">数量×単価＋送料−割引。申請すると、金額はサーバーが計算し直します。</span></p>
      </section>

      <section className="panel" aria-labelledby="f-reason">
        <h2 id="f-reason">購入の理由</h2>
        <div className={chg("reason")}><Textarea id="f-reason-t" label="購入理由（必須）" rows={5} maxLength={2000} value={f.reason} onChange={(v) => set("reason", v)}
          hint="次の4つを書くと、承認する人に伝わります。①何を実現したいか ②そのために何が必要か ③なぜこの商品か ④具体的な使い方" /></div>
        {matched.length > 0 && (
          <ul className="expense-hints" aria-label="規則の注意" data-testid="rule-hints">
            {matched.map((r) => <li key={r.id}><strong>確認してください</strong> 「{r.name}」: {r.description}（申請はできます。承認する人が内容を見て判断します）</li>)}
          </ul>
        )}
      </section>

      <section className="panel" aria-labelledby="f-rules">
        <h2 id="f-rules">申請前の確認</h2>
        {confirmRules.map((r) => <p key={r.id}><strong>{r.name}</strong>: {r.description}</p>)}
        <div className="field">
          <label><input type="checkbox" checked={f.receiptConfirmed} onChange={(e) => set("receiptConfirmed", e.target.checked)} /> 領収書が発行されることを確認しました（必須）</label>
        </div>
        {hintRules.length > 0 && (
          <details className="more">
            <summary>認められない支出の例（大学の規則）</summary>
            <ul>{hintRules.map((r) => <li key={r.id}><strong>{r.name}</strong>: {r.description}</li>)}</ul>
          </details>
        )}
      </section>

      <div className="expense-actions">
        <Button type="submit" fullWidth={false} disabled={busy}>{busy ? "送信しています…" : "申請する"}</Button>
        <Button variant="default" fullWidth={false} disabled={busy} onClick={() => void onSaveDraft()}>下書きとして保存</Button>
      </div>

      <Dialog open={np !== null} title="作品・イベントを登録する" onClose={() => setNp(null)} actions={<Button fullWidth={false} disabled={!np?.name.trim() || (np.draft && np.kind !== "other" && !np.slug.trim())} onClick={() => void onNewProject()}>登録する</Button>}>
        {np && (
          <div>
            <div className="field"><TextField id="np-name" label="名前（必須）" maxLength={80} value={np.name} onChange={(v: string) => setNp({ ...np, name: v })} /></div>
            <Select id="np-kind" label="種類" value={np.kind} onChange={(v) => setNp({ ...np, kind: v as Project["kind"], slug: suggestSlug(v as Project["kind"]) })}>
              {PROJECT_KINDS.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}
            </Select>
            {np.kind !== "other" && (
              <>
                <label className="check"><input type="checkbox" checked={np.draft} onChange={(e) => setNp({ ...np, draft: e.target.checked })} /> {np.kind === "work" ? "作品記事の下書きも同時に作る" : "イベントの報告記事の下書きも同時に作る"}</label>
                <p className="hint">公式サイトには公開されません（下書きとして保存。公開は編集者が行います）。あとから「記事・作品」で書き進められ、購入品・アセット・支出はこの作品・イベントの詳細にまとまります。</p>
                {np.draft && (
                  <div className="field">
                    <TextField id="np-slug" label="URL用の名前（英数字）" maxLength={100} pattern="[A-Za-z0-9][A-Za-z0-9._\-]*" autoCapitalize="none" autoCorrect="off" spellCheck={false} value={np.slug} onChange={(v: string) => setNp({ ...np, slug: v })} />
                    <p className="hint">公開したときのURLになり、<strong>作成後は変えられません</strong>。</p>
                  </div>
                )}
              </>
            )}
          </div>
        )}
      </Dialog>
    </form>
    <aside className="assist-side" aria-label="ぬるに相談"><AssistPanel ensureSaved={ensureSaved} product={product} onDraft={onAssistDraft} /></aside>
    </div>
  );
}

function NumField({ id, label, value, min, max, onChange, changed }: { changed?: boolean; id: string; label: string; value: string; min: number; max?: number; onChange: (v: string) => void }) {
  return (
    <div className={`field ${changed ? "chg" : ""}`}>
      <label htmlFor={id}>{label}</label>
      <input id={id} className="input" type="number" inputMode="numeric" min={min} max={max} step={1} value={value} onChange={(e) => onChange(e.target.value)} />
    </div>
  );
}
