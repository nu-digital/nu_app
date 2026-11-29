"use client";

import Link from "next/link";
import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import AssetForm from "@/components/assets/AssetForm";
import { AssetThumb, EnrichmentBadge } from "@/components/assets/EnrichmentInfo";
import ExpiryBadge from "@/components/assets/ExpiryBadge";
import { isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import { EmptyState, Loading } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { assetKindLabel, createAsset, licenseLabel, listAssets, sortAssets, type Asset } from "@/lib/assets";

export default function AssetsPage() {
  return <AppShell>{(me) => <List admin={isAdminRole(me.user.roles)} />}</AppShell>;
}

function List({ admin }: { admin: boolean }) {
  const toast = useToast();
  const [items, setItems] = useState<Asset[] | null>(null);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);
  const [v, setV] = useState(0);
  useEffect(() => {
    let alive = true;
    listAssets().then((r) => alive && setItems(sortAssets(r.items))).catch((e) => { if (alive) { setError(describe(e)); setItems([]); } });
    return () => { alive = false; };
  }, [v]);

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
      {items === null ? <Loading /> : items.length === 0 ? (
        !error && <EmptyState title="登録されたデジタルアセットはまだありません">{admin ? "「アセットを登録する」から追加するか、購入申請の承認画面から登録できます。" : "管理者が登録すると、ここに表示されます。"}</EmptyState>
      ) : (
        <ul className="items asset-list" data-testid="asset-list">
          {items.map((a) => (
            <li key={a.id} className="item asset-row" data-asset={a.name}>
              <AssetThumb asset={a} />
              <div className="grow">
                <p className="expense-title"><Link href={`/assets/${a.id}`}>{a.name}</Link></p>
                <p className="asset-tags"><Badge tone="neutral" icon={false}>{assetKindLabel(a.kind)}</Badge> <Badge tone={a.licenseType === "unknown" ? "warning" : "info"} icon={a.licenseType === "unknown" ? "?" : false}>ライセンス: {licenseLabel(a.licenseType)}</Badge>{a.enrichmentStatus !== undefined && <> <EnrichmentBadge status={a.enrichmentStatus} /></>}</p>
                <p className="user-id">
                  {a.seats ? `利用可能 ${a.seats}人` : "利用可能人数は未設定"} ・ 使用中 {a.userCount}人{a.purchaser ? ` ・ 購入者 ${a.purchaser}さん` : ""}
                </p>
              </div>
              <div className="asset-expiry"><ExpiryBadge expiresOn={a.expiresOn} /></div>
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}
