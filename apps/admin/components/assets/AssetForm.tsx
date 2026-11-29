"use client";

import { useState } from "react";

import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Select from "@/components/ui/Select";
import TextField from "@/components/ui/TextField";
import Textarea from "@/components/ui/Textarea";
import { describe } from "@/lib/api";
import { ASSET_KINDS, LICENSE_TYPES, type Asset, type AssetInput, type AssetKind, type LicenseType } from "@/lib/assets";

type Form = { name: string; kind: AssetKind; vendor: string; url: string; licenseType: LicenseType; seats: string; purchasedOn: string; priceYen: string; expiresOn: string; autoRenew: "" | "yes" | "no"; note: string };
const fromAsset = (a?: Asset): Form => ({
  name: a?.name ?? "", kind: a?.kind ?? "software", vendor: a?.vendor ?? "", url: a?.url ?? "", licenseType: a?.licenseType ?? "unknown", seats: a?.seats ? String(a.seats) : "", purchasedOn: a?.purchasedOn ?? "",
  priceYen: a?.priceYen != null ? String(a.priceYen) : "", expiresOn: a?.expiresOn ?? "", autoRenew: a?.autoRenew == null ? "" : a.autoRenew ? "yes" : "no", note: a?.note ?? "",
});

/** デジタルアセットの登録・編集フォーム（管理者向け）。ライセンスキー・パスワードは保存も表示もしない。 */
export default function AssetForm({ existing, onSubmit, onCancel }: { existing?: Asset; onSubmit: (b: AssetInput) => Promise<void>; onCancel?: () => void }) {
  const [f, setF] = useState<Form>(fromAsset(existing));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((c) => ({ ...c, [k]: v }));
  const id = existing?.id ?? "new";

  async function submit() {
    if (busy) return;
    if (!f.name.trim()) return setError("名前を入力してください。");
    const seats = f.seats.trim() === "" ? null : Math.trunc(Number(f.seats));
    if (seats !== null && (!Number.isFinite(seats) || seats < 1 || seats > 10000)) return setError("利用可能人数は1〜10000で入力してください。");
    const price = f.priceYen.trim() === "" ? null : Math.trunc(Number(f.priceYen));
    if (price !== null && (!Number.isFinite(price) || price < 0)) return setError("金額は0以上の整数で入力してください。");
    setBusy(true);
    setError("");
    try {
      await onSubmit({
        name: f.name.trim(), kind: f.kind, vendor: f.vendor.trim(), url: f.url.trim(), licenseType: f.licenseType, seats, purchasedOn: f.purchasedOn, priceYen: price,
        expiresOn: f.expiresOn, autoRenew: f.autoRenew === "" ? null : f.autoRenew === "yes", note: f.note.trim(),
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
