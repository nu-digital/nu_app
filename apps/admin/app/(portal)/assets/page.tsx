"use client";

import Link from "next/link";
import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import AssetForm from "@/components/assets/AssetForm";
import { AssetThumb } from "@/components/assets/EnrichmentInfo";
import ExpiryBadge from "@/components/assets/ExpiryBadge";
import { isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import { AvatarStack, PersonChip } from "@/components/ui/Avatar";
import VendorBadge from "@/components/assets/VendorBadge";
import { CardSkeleton, EmptyState } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { ASSET_KINDS, EMPTY_ASSET_FILTER, USAGE_SCOPES, assetKindLabel, createAsset, filterAssets, licenseLabel, listAssets, seatsText, sortAssets, usageScopeLabel, usageScopeTone, type Asset, type AssetFilter } from "@/lib/assets";

export default function AssetsPage() {
  return <AppShell>{(me) => <List admin={isAdminRole(me.user.roles)} />}</AppShell>;
}

function List({ admin }: { admin: boolean }) {
  const toast = useToast();
  const [items, setItems] = useState<Asset[] | null>(null);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);
  const [v, setV] = useState(0);
  const [f, setF] = useState<AssetFilter>(EMPTY_ASSET_FILTER);
  useEffect(() => {
    let alive = true;
    listAssets().then((r) => alive && setItems(sortAssets(r.items))).catch((e) => { if (alive) { setError(describe(e)); setItems([]); } });
    return () => { alive = false; };
  }, [v]);
  const shown = items ? filterAssets(items, f) : [];
  const filtered = f.q.trim() !== "" || f.kind !== "" || f.scope !== "" || f.expiring;

  return (
    <main className="page wide assets-page">
      <div className="page-head">
        <h1>デジタルアセット</h1>
        {admin && !adding && <Button fullWidth={false} onClick={() => setAdding(true)}>アセットを登録する</Button>}
      </div>
      <p className="lead">団体で購入したソフトウェア・素材・サブスクの一覧です。誰が使えるか、契約がいつまでかを確認できます。<span className="hint">ファイルの配布はしません。ライセンスキー・パスワードもここには保存しません。</span></p>
      {error && <Notice kind="error">{error}</Notice>}
      {adding && (
        <section className="panel" aria-labelledby="as-new">
          <h2 id="as-new">アセットを登録する</h2>
          <AssetForm onCancel={() => setAdding(false)} onSubmit={async (b) => { await createAsset(b); setAdding(false); setV((x) => x + 1); toast("success", "登録しました。"); }} />
        </section>
      )}

      <div className="toolbar" role="search">
        <div className="field search-field">
          <label htmlFor="aq" className="visually-hidden">アセットを探す</label>
          <input id="aq" className="input" type="search" placeholder="アセットを探す（名前・購入元・メンバー・作品）" value={f.q} onChange={(e) => setF({ ...f, q: e.target.value })} />
        </div>
      </div>
      <div className="chips" role="group" aria-label="種類">
        <button type="button" className="chip" aria-pressed={f.kind === ""} onClick={() => setF({ ...f, kind: "" })}>すべて</button>
        {ASSET_KINDS.map((k) => <button key={k.value} type="button" className="chip" aria-pressed={f.kind === k.value} onClick={() => setF({ ...f, kind: f.kind === k.value ? "" : k.value })}>{k.label}</button>)}
      </div>
      <div className="chips" role="group" aria-label="利用形態・期限">
        {USAGE_SCOPES.map((s) => <button key={s.value} type="button" className="chip" data-scope={s.value} aria-pressed={f.scope === s.value} onClick={() => setF({ ...f, scope: f.scope === s.value ? "" : s.value })}>{s.label}</button>)}
        <span className="chip-sep" aria-hidden="true" />
        <button type="button" className="chip" aria-pressed={f.expiring} onClick={() => setF({ ...f, expiring: !f.expiring })}>期限が近い・切れた</button>
      </div>
      <p className="result-count" aria-live="polite">{items === null ? "" : `${shown.length}件のアセット`}</p>

      {items === null ? <CardSkeleton /> : shown.length === 0 ? (
        !error && (filtered
          ? <EmptyState title="条件に合うアセットはありません" action={<Button variant="default" fullWidth={false} onClick={() => setF(EMPTY_ASSET_FILTER)}>条件をリセット</Button>}>検索語や絞り込みを変えてみてください。</EmptyState>
          : <EmptyState title="登録されたデジタルアセットはまだありません">{admin ? "「アセットを登録する」から追加するか、購入申請の承認画面から登録できます。" : "管理者が登録すると、ここに表示されます。"}</EmptyState>)
      ) : (
        <ul className="grid asset-grid" data-testid="asset-list">
          {shown.map((a) => {
            const seats = seatsText(a);
            const scope = a.usageScope ?? "unconfirmed";
            return (
              <li key={a.id} data-asset={a.name}>
                <Link className="item-card" href={`/assets/${a.id}`} data-name={a.name}>
                  <div className="thumb">
                    {a.imageMediaId ? <AssetThumb asset={a} /> : <span className="thumb-asset-empty" aria-hidden="true">{Array.from(a.name)[0]}</span>}
                    <span className="thumb-vendor"><VendorBadge vendor={a.vendor} url={a.url} /></span>
                    {a.expiresOn && <span className="thumb-expiry"><ExpiryBadge expiresOn={a.expiresOn} /></span>}
                  </div>
                  <div className="item-body">
                    <h2>{a.name}</h2>
                    <p className="asset-card-meta">
                      <Badge tone={usageScopeTone(scope)} icon={scope === "unconfirmed" ? "?" : false}>{usageScopeLabel(scope)}</Badge>
                      <Badge tone="neutral" icon={false}>{assetKindLabel(a.kind)}</Badge>
                      <Badge tone={a.licenseType === "unknown" ? "warning" : "info"} icon={a.licenseType === "unknown" ? "?" : false}>ライセンス: {licenseLabel(a.licenseType)}</Badge>
                    </p>
                    {seats && <p className="seat-line" data-full={seats.full ? "true" : "false"}>{seats.text}</p>}
                    {a.projects && a.projects.length > 0 && <p className="asset-card-projects">使っている作品: {a.projects.join("、")}</p>}
                  </div>
                </Link>
                {/* アイコンの行はリンクの外（クリックで名前の一覧を開くため） */}
                <div className="asset-card-people">
                  {a.buyer && <PersonChip name={a.buyer.displayName} mediaId={a.buyer.avatarMediaId} linked={a.buyer.linked} role="購入" />}
                  {a.members && a.members.length > 0 && <AvatarStack people={a.members.map((m) => ({ userId: m.userId, displayName: m.displayName, avatarMediaId: m.avatarMediaId }))} max={4} size={24} label="利用できるメンバー" />}
                  {a.userCount > 0 && <span className="hint">利用 {a.userCount}人</span>}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </main>
  );
}
