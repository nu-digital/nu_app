import MediaImg from "@/components/MediaImg";
import Badge from "@/components/ui/Badge";
import { enrichmentView, type Asset } from "@/lib/assets";

const safeHref = (u: string) => (/^https?:\/\//i.test(u) ? u : "");

/** 補完の状態の札（確認済み／暫定（要確認）／未補完）。色だけに頼らず、記号と文字で示す。 */
export function EnrichmentBadge({ status }: { status: string | undefined }) {
  const v = enrichmentView(status);
  return <span data-testid="enrichment" data-status={v.key}><Badge tone={v.tone} icon={v.icon}>補完: {v.label}</Badge></span>;
}

/** 一覧用の小さい画像（無ければ何も出さない） */
export function AssetThumb({ asset }: { asset: Pick<Asset, "imageMediaId" | "name"> }) {
  return asset.imageMediaId ? <MediaImg id={asset.imageMediaId} className="asset-thumb" alt={`${asset.name}の画像`} lazy /> : null;
}

/** 詳細用: 画像・出典のリンク・利用条件のメモ・補完の状態の説明 */
export function EnrichmentDetail({ asset }: { asset: Asset }) {
  const v = enrichmentView(asset.enrichmentStatus);
  const src = asset.imageSourceUrl ?? "";
  const href = safeHref(src);
  return (
    <div className="asset-enrichment" data-testid="asset-enrichment">
      <p><EnrichmentBadge status={asset.enrichmentStatus} /> <span className="hint">{v.help}</span></p>
      {asset.imageMediaId && (
        <div className="request-image-view">
          <MediaImg id={asset.imageMediaId} className="request-image-img" alt={`${asset.name}の画像（サーバーに保存したコピー）`} />
          <div>
            {src && <p className="user-id" data-testid="asset-image-source">出典: {href ? <a href={href} target="_blank" rel="noopener noreferrer">{src}</a> : src}</p>}
            {asset.imageNote && <p className="user-id" data-testid="asset-image-note">利用条件の扱い: {asset.imageNote}</p>}
          </div>
        </div>
      )}
      {asset.imageMediaId && <p className="hint">画像は、元のサイトではなくサーバーに保存したコピーです。権利者から求められたら削除します。</p>}
    </div>
  );
}
