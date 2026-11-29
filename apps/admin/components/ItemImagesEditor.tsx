"use client";

import { useEffect, useRef } from "react";

import ImageDropzone, { type DropzoneItem } from "@/components/ImageDropzone";
import { mediaUrl } from "@/lib/api";
import { MAX_ITEM_IMAGES, newKey, type ImageEntry } from "@/lib/item-images";

/**
 * 物品の画像の編集（複数枚・メインの選択・並べ替え・削除・追加前のプレビュー）。共通部品 ImageDropzone の物品向けの包み。
 * 保存は親が lib/item-images の commitImages で行う。ここでは並びを編集するだけ（ファイルはまだ送らない）。
 * 先頭がメイン（一覧のカードに出る画像）。削除は直後に「元に戻す」できる。
 */
export default function ItemImagesEditor({ entries, onChange, onError, disabled, busy }: { entries: ImageEntry[]; onChange: (e: ImageEntry[]) => void; onError: (text: string) => void; disabled?: boolean; busy?: boolean }) {
  const urls = useRef<Set<string>>(new Set());
  const removed = useRef<Map<string, ImageEntry>>(new Map());
  // 作ったプレビューURLは、画面を離れるときにまとめて解放する
  useEffect(() => { const u = urls.current; return () => u.forEach((x) => URL.revokeObjectURL(x)); }, []);

  const items: DropzoneItem[] = entries.map((e, i) => (e.kind === "existing"
    ? { key: e.key, src: mediaUrl(e.mediaId), alt: `写真${i + 1}` }
    : { key: e.key, src: e.previewUrl, alt: `追加する写真${i + 1}`, badge: "未保存" }));

  function onFiles(files: File[], replaceIndex?: number) {
    const fresh: ImageEntry[] = files.map((file) => {
      const previewUrl = URL.createObjectURL(file);
      urls.current.add(previewUrl);
      return { key: newKey(), kind: "new", file, previewUrl };
    });
    if (replaceIndex !== undefined && entries[replaceIndex]) {
      const next = [...entries];
      removed.current.set(entries[replaceIndex].key, entries[replaceIndex]);
      next.splice(replaceIndex, 1, ...fresh.slice(0, 1));
      onChange(next);
    } else {
      onChange([...entries, ...fresh]);
    }
  }
  const onMove = (from: number, to: number) => {
    if (to < 0 || to >= entries.length || from === to) return;
    const next = [...entries];
    const [e] = next.splice(from, 1);
    next.splice(to, 0, e);
    onChange(next);
  };
  const onRemove = (i: number) => { removed.current.set(entries[i].key, entries[i]); onChange(entries.filter((_, j) => j !== i)); };
  const onRestore = (key: string, index: number) => {
    const e = removed.current.get(key);
    if (!e) return;
    const next = [...entries];
    next.splice(Math.min(index, next.length), 0, e);
    onChange(next);
  };

  return (
    <div className="images-editor" data-testid="images-editor">
      <ImageDropzone
        items={items} max={MAX_ITEM_IMAGES} capture disabled={disabled} busy={busy} inputId="item-images-input" testId="item-dropzone"
        onFiles={onFiles} onRemove={onRemove} onMove={onMove} onRestore={onRestore} onError={onError}
      />
      <p className="hint">JPEG・PNG・WebP（1枚10MiBまで・{MAX_ITEM_IMAGES}枚まで）。先頭の写真が一覧に出ます。「保存する」を押すまで反映されません。</p>
    </div>
  );
}
