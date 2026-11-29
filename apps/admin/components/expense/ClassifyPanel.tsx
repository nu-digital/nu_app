"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import Select from "@/components/ui/Select";
import TextField from "@/components/ui/TextField";
import Textarea from "@/components/ui/Textarea";
import { useToast } from "@/components/ui/Toast";
import MediaImg from "@/components/MediaImg";
import { describe, listCategories, mediaUrl, setItemImages, uploadMedia, type Category } from "@/lib/api";
import {
  ASSET_KINDS, CLASS_CHOICES, LICENSE_TYPES, classLabel, classifyRequest, getAdminRequest, isReceivedStatus, planFromRequest, planProblem, registerAsset, registerErrorText, registerInventory, suggestionView,
  type AssetKind, type Classification, type ClassKind, type LicenseType, type RegisterPlan,
} from "@/lib/assets";
import { productImageUrl, readProduct, type ExpenseRequest } from "@/lib/expense";

type Choice = ClassKind | "later";
const choiceOf = (c: Classification | undefined): Choice => (c?.classification ? c.classification : "later");

/**
 * 購入品の分類と物品管理への登録（管理者向け。権限はAPIが決める）。
 * 「この購入品を物品管理に追加しますか？」→ 準備（申請の商品名・数量を引き継ぐ）→ 実物の受領を確認して登録。
 * 提案（キーワードの規則）は確定ではない。確定は管理者。
 */
export default function ClassifyPanel({ request, onChanged }: { request: ExpenseRequest; onChanged?: () => void }) {
  const toast = useToast();
  const [cls, setCls] = useState<Classification | null | undefined>(undefined);
  const [error, setError] = useState("");
  const [choice, setChoice] = useState<Choice>("later");
  const [cats, setCats] = useState<Category[]>([]);
  const [plan, setPlan] = useState<RegisterPlan>(() => planFromRequest(request, null));
  const [existing, setExisting] = useState("");
  const [received, setReceived] = useState(false);
  const [asset, setAsset] = useState<{ kind: AssetKind; licenseType: LicenseType; seats: string; expiresOn: string; note: string }>({ kind: "software", licenseType: "unknown", seats: "", expiresOn: "", note: "" });
  const [image, setImage] = useState("");
  const [usePhoto, setUsePhoto] = useState(true);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<{ kind: "item"; id: string; added: boolean } | { kind: "asset"; id: string } | null>(null);

  const load = useCallback(async () => {
    try {
      const d = await getAdminRequest(request.id);
      setCls(d.classification ?? null);
      if (d.classification) {
        setChoice(choiceOf(d.classification));
        setPlan(planFromRequest(request, d.classification.registerPlan));
      }
    } catch (e) {
      setError(describe(e));
      setCls(null);
    }
  }, [request]);
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);
  useEffect(() => {
    if (choice !== "inventory") return;
    let alive = true;
    listCategories().then((r) => alive && setCats(r.items)).catch(() => undefined);
    return () => { alive = false; };
  }, [choice]);
  // 申請の商品URLの画像（あれば）を、物品の写真の候補として出す。読み取れなくてもよい
  useEffect(() => {
    if (choice !== "inventory" || request.imageMediaId || !/^https?:\/\//i.test(request.url)) return;
    let alive = true;
    readProduct(request.url).then((p) => alive && setImage(p.product?.imageUrl ?? "")).catch(() => undefined);
    return () => { alive = false; };
  }, [choice, request.url, request.imageMediaId]);

  if (cls === undefined) return null;
  if (cls === null) return error ? <Notice kind="error">{error}</Notice> : null;

  const sug = suggestionView(cls.suggestion);
  const linked = cls.linkedItemId || (done?.kind === "item" ? done.id : "");
  const assetId = cls.assetId || (done?.kind === "asset" ? done.id : "");
  const registered = Boolean(linked || assetId);
  const canRegister = isReceivedStatus(request.status);
  const dups = cls.duplicates ?? [];
  const categoryId = plan.categoryId || cats.find((c) => c.system)?.id || cats[0]?.id || "";
  const setP = <K extends keyof RegisterPlan>(k: K, v: RegisterPlan[K]) => setPlan((p) => ({ ...p, [k]: v }));

  async function run(f: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await f();
    } catch (e) {
      setError(registerErrorText(e) ?? describe(e));
      await load();
    } finally {
      setBusy(false);
    }
  }
  const save = () => run(async () => {
    if (choice === "inventory") {
      const m = planProblem({ ...plan, categoryId });
      if (m) throw new Error(m);
      await classifyRequest(request.id, "inventory", { ...plan, categoryId });
    } else {
      await classifyRequest(request.id, choice === "later" ? "" : choice);
    }
    await load();
    onChanged?.();
    toast("success", choice === "later" ? "分類を保留にしました。" : `「${classLabel(choice)}」として保存しました。`);
  });
  const registerItem = () => run(async () => {
    const m = planProblem({ ...plan, categoryId });
    if (m) throw new Error(m);
    const r = await registerInventory(request.id, { received: true, ...plan, categoryId, ...(existing ? { existingItemId: existing } : {}) });
    setDone({ kind: "item", id: r.itemId, added: r.kind === "added" });
    // 商品URLの画像を、新しい物品の写真にする（できなくても登録は完了している）
    if (usePhoto && request.imageMediaId && r.kind === "created") {
      // 申請に保存済みの画像（サーバー上のコピー）を引き継ぐ。ほかの人がアップロードした画像で拒否されたら、コピーを取り直して自分のものとして登録する
      try {
        try {
          await setItemImages(r.itemId, [request.imageMediaId]);
        } catch {
          const blob = await (await fetch(mediaUrl(request.imageMediaId), { credentials: "same-origin" })).blob();
          const media = await uploadMedia(new File([blob], "product", { type: blob.type }), "inventory");
          await setItemImages(r.itemId, [media.id]);
        }
      } catch {
        toast("error", "物品は登録しましたが、申請の商品画像は引き継げませんでした。物品の編集画面から写真を追加できます。");
      }
    } else if (usePhoto && image && r.kind === "created") {
      try {
        const blob = await (await fetch(productImageUrl(image), { credentials: "same-origin" })).blob();
        const media = await uploadMedia(new File([blob], "product", { type: blob.type }), "inventory");
        await setItemImages(r.itemId, [media.id]);
      } catch {
        toast("error", "物品は登録しましたが、商品画像は取り込めませんでした。物品の編集画面から写真を追加できます。");
      }
    }
    await load();
    onChanged?.();
    toast("success", r.kind === "added" ? "既存の物品に数量を追加しました。" : "物品管理に登録しました。");
  });
  const registerAsAsset = () => run(async () => {
    const seats = asset.seats.trim() === "" ? null : Math.trunc(Number(asset.seats));
    const a = await registerAsset(request.id, {
      received: true, name: request.title, kind: asset.kind, vendor: request.vendor, url: request.url, licenseType: asset.licenseType, seats, expiresOn: asset.expiresOn, note: asset.note,
      priceYen: request.actualTotalYen ?? request.plannedTotalYen, purchasedOn: request.purchasedOn ?? "",
    });
    setDone({ kind: "asset", id: a.id });
    await load();
    onChanged?.();
    toast("success", "デジタルアセットとして登録しました。");
  });

  return (
    <section className="classify" aria-labelledby={`cl-${request.id}`} data-testid="classify-panel">
      <h3 id={`cl-${request.id}`}>この購入品を物品管理に追加しますか？</h3>
      {sug && (
        <p className="classify-suggest" data-testid="class-suggestion">
          <Badge tone={sug.needsCheck ? "warning" : "info"} icon={sug.needsCheck ? "!" : "★"}>{sug.needsCheck ? "提案（要確認）" : "提案"}</Badge>{" "}
          「{sug.label}」が当てはまりそうです。<span className="hint">キーワードによる提案で、確定ではありません。決めるのは管理者です。</span>
        </p>
      )}
      {error && <Notice kind="error">{error}</Notice>}

      {registered ? (
        <div data-testid="class-registered">
          <p><Badge tone="success">登録済み</Badge> {linked ? <>物品管理に登録されています。<Link href={`/inventory/${linked}`}>物品を開く</Link></> : <>デジタルアセットとして登録されています。<Link href={`/assets/${assetId}`}>アセットを開く</Link></>}</p>
          {linked && <p className="hint">物品の写真は、<Link href={`/admin/inventory/${linked}`}>物品の編集画面</Link>で追加・変更できます。この申請から二重に登録されることはありません。</p>}
        </div>
      ) : (
        <>
          <div role="radiogroup" aria-label="購入品の分類" className="class-choices">
            {CLASS_CHOICES.map((c) => (
              <label key={c.value} className={c.value === choice ? "on" : undefined}>
                <input type="radio" name={`class-${request.id}`} checked={c.value === choice} onChange={() => setChoice(c.value)} />
                <span><strong>{c.label}</strong><span className="hint">{c.hint}</span></span>
              </label>
            ))}
          </div>

          {choice === "inventory" && (
            <div className="classify-form" data-testid="plan-form">
              <p className="hint">申請の内容を引き継いでいます。必要なところだけ直してください。</p>
              {dups.length > 0 && (
                <fieldset className="class-dups" data-testid="duplicates">
                  <legend><Badge tone="warning" icon="!">似た名前の物品があります</Badge></legend>
                  <label><input type="radio" name={`dup-${request.id}`} checked={existing === ""} onChange={() => setExisting("")} /> 新しい物品として作成する</label>
                  {dups.map((d) => (
                    <label key={d.itemId}><input type="radio" name={`dup-${request.id}`} checked={existing === d.itemId} onChange={() => setExisting(d.itemId)} /> 既存の物品「{d.name}」に数量を追加する <Link href={`/inventory/${d.itemId}`}>確認</Link></label>
                  ))}
                  <p className="hint">自動では結び付けません。同じものか確認して選んでください。</p>
                </fieldset>
              )}
              <TextField id={`pl-name-${request.id}`} label="物品名（必須）" maxLength={100} value={plan.name} onChange={(v: string) => setP("name", v)} />
              <div className="classify-row">
                <Select id={`pl-cat-${request.id}`} label="カテゴリ（物品のカテゴリ）" value={categoryId} onChange={(v) => setP("categoryId", v)} disabled={existing !== ""}>
                  {cats.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                </Select>
                <div className="field">
                  <label htmlFor={`pl-qty-${request.id}`}>{existing ? "追加する数量" : "数量"}</label>
                  <input id={`pl-qty-${request.id}`} className="input" type="number" inputMode="numeric" min={1} max={10000} value={plan.quantity} onChange={(e) => setP("quantity", Math.trunc(Number(e.target.value)))} />
                </div>
              </div>
              <TextField id={`pl-loc-${request.id}`} label="保管場所" maxLength={50} value={plan.location} onChange={(v: string) => setP("location", v)} />
              <Textarea id={`pl-desc-${request.id}`} label="説明" rows={3} maxLength={1000} value={plan.description} onChange={(v) => setP("description", v)} />
              {request.imageMediaId && !existing && (
                <label className="class-photo" data-testid="photo-from-request">
                  <input type="checkbox" checked={usePhoto} onChange={(e) => setUsePhoto(e.target.checked)} />
                  <MediaImg id={request.imageMediaId} className="class-photo-img" alt="申請に保存済みの商品画像" />
                  申請に保存済みの商品画像を、物品の写真として引き継ぐ
                </label>
              )}
              {!request.imageMediaId && image && !existing && (
                <label className="class-photo" data-testid="photo-candidate">
                  <input type="checkbox" checked={usePhoto} onChange={(e) => setUsePhoto(e.target.checked)} />
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img src={productImageUrl(image)} alt="申請の商品URLから読み取った画像" width={64} height={64} /> この商品画像を物品の写真にする
                </label>
              )}
            </div>
          )}

          {choice === "digital_asset" && (
            <div className="classify-form" data-testid="asset-form">
              <p className="hint">名前・購入元・URL・金額・購入日は申請から引き継ぎます。ライセンス形態が分からなければ「不明」のままで構いません。<strong>ライセンスキー・パスワードは入力しないでください（保存しません）。</strong></p>
              <div className="classify-row">
                <Select id={`as-kind-${request.id}`} label="種類" value={asset.kind} onChange={(v) => setAsset({ ...asset, kind: v as AssetKind })}>
                  {ASSET_KINDS.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}
                </Select>
                <Select id={`as-lic-${request.id}`} label="ライセンス形態" value={asset.licenseType} onChange={(v) => setAsset({ ...asset, licenseType: v as LicenseType })}>
                  {LICENSE_TYPES.map((k) => <option key={k.value} value={k.value}>{k.label}</option>)}
                </Select>
              </div>
              <div className="classify-row">
                <div className="field"><label htmlFor={`as-seats-${request.id}`}>利用可能人数（分かれば）</label><input id={`as-seats-${request.id}`} className="input" type="number" inputMode="numeric" min={1} value={asset.seats} onChange={(e) => setAsset({ ...asset, seats: e.target.value })} /></div>
                <div className="field"><label htmlFor={`as-exp-${request.id}`}>契約期限（あれば）</label><input id={`as-exp-${request.id}`} className="input" type="date" value={asset.expiresOn} onChange={(e) => setAsset({ ...asset, expiresOn: e.target.value })} /></div>
              </div>
              <Textarea id={`as-note-${request.id}`} label="備考" rows={2} maxLength={1000} value={asset.note} onChange={(v) => setAsset({ ...asset, note: v })} />
            </div>
          )}

          <div className="expense-actions">
            <Button variant="default" fullWidth={false} disabled={busy} onClick={() => void save()}>{choice === "inventory" ? "準備を保存する" : "この分類で保存する"}</Button>
          </div>
          {cls.classification && <p className="hint" data-testid="class-saved">保存済み: {classLabel(cls.classification)}</p>}

          {(choice === "inventory" || choice === "digital_asset") && (
            <div className="classify-register">
              <h4>{choice === "inventory" ? "物品管理に登録する" : "アセットとして登録する"}</h4>
              {!canRegister ? (
                <p className="hint" data-testid="register-wait">承認しても、この時点では登録されません。<strong>購入の報告のあとに、実物を受け取ったことを確認してから</strong>登録します。登録すると、物品は貸出できるようになります。</p>
              ) : (
                <>
                  <label className="class-received"><input type="checkbox" checked={received} onChange={(e) => setReceived(e.target.checked)} /> {choice === "inventory" ? "実物を受け取ったことを確認しました（必須）" : "購入・入手を確認しました（必須）"}</label>
                  <div className="expense-actions">
                    <Button fullWidth={false} disabled={busy || !received} onClick={() => void (choice === "inventory" ? registerItem() : registerAsAsset())}>
                      {choice === "inventory" ? (existing ? "既存の物品に数量を追加する" : "物品管理に登録する") : "アセットとして登録"}
                    </Button>
                  </div>
                </>
              )}
            </div>
          )}
        </>
      )}
    </section>
  );
}
