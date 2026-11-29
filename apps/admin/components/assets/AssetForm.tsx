"use client";

import { useEffect, useState } from "react";

import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Select from "@/components/ui/Select";
import TextField from "@/components/ui/TextField";
import Textarea from "@/components/ui/Textarea";
import { describe } from "@/lib/api";
import { getMeta, type Project } from "@/lib/expense";
import { ASSET_KINDS, LICENSE_TYPES, USAGE_SCOPES, type Asset, type AssetInput, type AssetKind, type LicenseType, type UsageScope } from "@/lib/assets";

type Form = { name: string; kind: AssetKind; vendor: string; url: string; licenseType: LicenseType; seats: string; purchasedOn: string; priceYen: string; expiresOn: string; autoRenew: "" | "yes" | "no"; note: string; usageScope: UsageScope; scopeProjectId: string };
const fromAsset = (a?: Asset): Form => ({
  name: a?.name ?? "", kind: a?.kind ?? "software", vendor: a?.vendor ?? "", url: a?.url ?? "", licenseType: a?.licenseType ?? "unknown", seats: a?.seats ? String(a.seats) : "", purchasedOn: a?.purchasedOn ?? "",
  priceYen: a?.priceYen != null ? String(a.priceYen) : "", expiresOn: a?.expiresOn ?? "", autoRenew: a?.autoRenew == null ? "" : a.autoRenew ? "yes" : "no", note: a?.note ?? "",
  usageScope: a?.usageScope ?? "unconfirmed", scopeProjectId: a?.scopeProjectId ?? "",
});

/** デジタルアセットの登録・編集フォーム（管理者向け）。ライセンスキー・パスワードは保存も表示もしない。 */
export default function AssetForm({ existing, onSubmit, onCancel }: { existing?: Asset; onSubmit: (b: AssetInput) => Promise<void>; onCancel?: () => void }) {
  const [f, setF] = useState<Form>(fromAsset(existing));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((c) => ({ ...c, [k]: v }));
  const id = existing?.id ?? "new";
  const [projects, setProjects] = useState<Project[]>([]);
  useEffect(() => {
    let alive = true;
    getMeta().then((m) => alive && setProjects(m.projects)).catch(() => undefined);
    return () => { alive = false; };
  }, []);

  async function submit() {
    if (busy) return;
    if (!f.name.trim()) return setError("名前を入力してください。");
    const seats = f.seats.trim() === "" ? null : Math.trunc(Number(f.seats));
    if (seats !== null && (!Number.isFinite(seats) || seats < 1 || seats > 10000)) return setError("利用可能人数は1〜10000で入力してください。");
    const price = f.priceYen.trim() === "" ? null : Math.trunc(Number(f.priceYen));
    if (price !== null && (!Number.isFinite(price) || price < 0)) return setError("金額は0以上の整数で入力してください。");
    if (f.usageScope === "seat_limited" && seats === null) return setError("「人数（席）に上限あり」では、利用可能人数を入力してください。");
    if (f.usageScope === "project_only" && !f.scopeProjectId) return setError("「特定の作品・イベントに限定」では、対象の作品・イベントを選んでください。");
    setBusy(true);
    setError("");
    try {
      await onSubmit({
        name: f.name.trim(), kind: f.kind, vendor: f.vendor.trim(), url: f.url.trim(), licenseType: f.licenseType, seats, purchasedOn: f.purchasedOn, priceYen: price,
        expiresOn: f.expiresOn, autoRenew: f.autoRenew === "" ? null : f.autoRenew === "yes", note: f.note.trim(),
        usageScope: f.usageScope, scopeProjectId: f.usageScope === "project_only" ? f.scopeProjectId : "",
      });
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="asset-form" onSubmit={(e) => { e.preventDefault(); void submit(); }} noValidate>
      {error && <Notice kind="error">{error}</Notice>}
      <p className="hint" data-testid="asset-secret-note"><strong>ライセンスキー・パスワードは入力しないでください。</strong>保存も表示もしません。ここで管理するのは、ライセンスの条件と誰が使っているかです。アセットのファイル自体の配布はしません。</p>
      <TextField id={`af-name-${id}`} label="名前（必須）" maxLength={200} value={f.name} onChange={(v: string) => set("name", v)} />
      <div className="classify-row">
        <Select id={`af-kind-${id}`} label="種類" value={f.kind} onChange={(v) => set("kind", v as AssetKind)}>{ASSET_KINDS.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}</Select>
        <Select id={`af-lic-${id}`} label="ライセンス形態" value={f.licenseType} onChange={(v) => set("licenseType", v as LicenseType)}>{LICENSE_TYPES.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}</Select>
      </div>
      <Select id={`af-scope-${id}`} label="利用形態（ライセンス条件に合わせて設定）" value={f.usageScope} onChange={(v) => set("usageScope", v as UsageScope)}>
        {USAGE_SCOPES.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}
      </Select>
      <p className="hint scope-help" data-testid="scope-hint">{USAGE_SCOPES.find((k) => k.value === f.usageScope)?.hint} 購入元（Unity Asset Storeなど）だけで全員が使えるとは判断せず、実際のライセンス条件を確認して設定してください。</p>
      {f.usageScope === "project_only" && (
        <Select id={`af-proj-${id}`} label="対象の作品・イベント" value={f.scopeProjectId} onChange={(v) => set("scopeProjectId", v)}>
          <option value="">選んでください</option>
          {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </Select>
      )}
      <div className="classify-row">
        <TextField id={`af-vendor-${id}`} label="購入元" maxLength={200} value={f.vendor} onChange={(v: string) => set("vendor", v)} />
        <div className="field"><label htmlFor={`af-url-${id}`}>URL</label><input id={`af-url-${id}`} className="input" type="url" inputMode="url" maxLength={2000} placeholder="https://" value={f.url} onChange={(e) => set("url", e.target.value)} /></div>
      </div>
      <div className="classify-row">
        <div className="field"><label htmlFor={`af-seats-${id}`}>利用可能人数（分かれば）</label><input id={`af-seats-${id}`} className="input" type="number" inputMode="numeric" min={1} max={10000} value={f.seats} onChange={(e) => set("seats", e.target.value)} /></div>
        <div className="field"><label htmlFor={`af-price-${id}`}>金額（円）</label><input id={`af-price-${id}`} className="input" type="number" inputMode="numeric" min={0} value={f.priceYen} onChange={(e) => set("priceYen", e.target.value)} /></div>
      </div>
      <div className="classify-row">
        <div className="field"><label htmlFor={`af-buy-${id}`}>購入日</label><input id={`af-buy-${id}`} className="input" type="date" value={f.purchasedOn} onChange={(e) => set("purchasedOn", e.target.value)} /></div>
        <div className="field"><label htmlFor={`af-exp-${id}`}>契約期限（あれば）</label><input id={`af-exp-${id}`} className="input" type="date" value={f.expiresOn} onChange={(e) => set("expiresOn", e.target.value)} /></div>
      </div>
      <Select id={`af-renew-${id}`} label="自動更新" value={f.autoRenew} onChange={(v) => set("autoRenew", v as Form["autoRenew"])}>
        <option value="">不明・なし</option><option value="yes">自動更新あり</option><option value="no">自動更新なし</option>
      </Select>
      <Textarea id={`af-note-${id}`} label="備考" rows={3} maxLength={1000} value={f.note} onChange={(v) => set("note", v)} />
      <div className="expense-actions">
        <Button type="submit" fullWidth={false} disabled={busy}>{busy ? "保存しています…" : existing ? "保存する" : "登録する"}</Button>
        {onCancel && <Button variant="default" fullWidth={false} disabled={busy} onClick={onCancel}>キャンセル</Button>}
      </div>
    </form>
  );
}
