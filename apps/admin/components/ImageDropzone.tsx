"use client";

import { useId, useRef, useState } from "react";

import { ACCEPT_ATTR, selectImageFiles } from "@/lib/image-files";

/** 表示する1枚。src は画像のURL（メディアのURL・プレビューのURL）。 */
export type DropzoneItem = { key: string; src: string; alt: string; badge?: string };

/**
 * 写真が主役の画像アップロード領域（共通部品）。
 * - 空のときは正方形のグレーの領域。全体をクリック・タップ（Enter/Space）で選択、ドラッグ＆ドロップにも対応
 * - 入っているときは先頭の1枚を正方形でプレビューし、「変更」「削除」を重ねる。2枚目以降は小さなサムネイルの列
 * - 削除は確認ダイアログを出さず、直後に「元に戻す」を出す
 * - capture を付けるとスマホで「撮影する」ボタンが出る（PCでは通常のファイル選択）
 * - 保存・アップロードはしない。選ばれたファイル（検査済み）と並びの変更を、親へコールバックで渡すだけ
 * 形式・大きさの検査はここでは案内のため。本当の検査はAPIが行う。
 */
export type ImageDropzoneProps = {
  items: DropzoneItem[];
  /** 検査を通ったファイル。replaceIndex があれば、その位置の1枚を置き換える（「変更」） */
  onFiles: (files: File[], replaceIndex?: number) => void;
  onRemove: (index: number) => void;
  /** 並べ替え・メインの変更。渡さなければ並べ替えのボタンは出さない */
  onMove?: (from: number, to: number) => void;
  /** 「元に戻す」。削除した位置と項目のkeyで呼ぶ。渡さなければ元に戻すは出さない */
  onRestore?: (key: string, index: number) => void;
  onError: (text: string) => void;
  /** 最大枚数。1なら単数（ドロップ・変更は常に置き換え） */
  max?: number;
  /** 領域の比率。既定は正方形 */
  aspect?: "square" | "wide";
  capture?: boolean;
  disabled?: boolean;
  /** アップロード・保存の処理中（操作を止めて「処理しています」を出す） */
  busy?: boolean;
  /** スクリーンリーダー用の名前の接頭辞（例「写真」）と、空のときの案内 */
  noun?: string;
  emptyText?: string;
  /** 主入力のid（e2e・labelの紐付け用） */
  inputId?: string;
  testId?: string;
};

function CameraIcon() {
  return (
    <svg width="40" height="40" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M4 8h3l1.5-2h7L17 8h3a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1Z" />
      <circle cx="12" cy="13" r="3.5" />
    </svg>
  );
}
function PlusIcon() {
  return (
    <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}

export default function ImageDropzone({
  items, onFiles, onRemove, onMove, onRestore, onError, max = 8, aspect = "square", capture, disabled, busy, noun = "写真", emptyText, inputId, testId,
}: ImageDropzoneProps) {
  const autoId = useId();
  const mainId = inputId ?? `dz-${autoId}`;
  const addInput = useRef<HTMLInputElement>(null);
  const replaceInput = useRef<HTMLInputElement>(null);
  const cameraInput = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  const depth = useRef(0);
  const [undo, setUndo] = useState<{ key: string; index: number } | null>(null);
  const off = !!disabled || !!busy;
  const single = max === 1;
  const full = items.length >= max;
  const label = (i: number) => `${noun}${i + 1}`;

  function receive(list: FileList | File[] | null, replaceIndex?: number) {
    const files = list ? Array.from(list) : [];
    if (files.length === 0 || off) return;
    const replacing = replaceIndex !== undefined || (single && items.length > 0);
    const { accepted, problems } = selectImageFiles(files, replacing ? 1 : max - items.length, max);
    if (problems.length > 0) onError(problems.join(" "));
    if (accepted.length > 0) { setUndo(null); onFiles(accepted, replacing ? (replaceIndex ?? 0) : undefined); }
  }
  const reset = (el: HTMLInputElement | null) => { if (el) el.value = ""; };

  const dnd = off ? {} : {
    onDragEnter: (e: React.DragEvent) => { if (!e.dataTransfer.types.includes("Files")) return; e.preventDefault(); depth.current++; setDragging(true); },
    onDragOver: (e: React.DragEvent) => { if (!e.dataTransfer.types.includes("Files")) return; e.preventDefault(); e.dataTransfer.dropEffect = "copy"; },
    onDragLeave: () => { depth.current = Math.max(0, depth.current - 1); if (depth.current === 0) setDragging(false); },
    onDrop: (e: React.DragEvent) => { e.preventDefault(); depth.current = 0; setDragging(false); receive(e.dataTransfer.files); },
  };

  const remove = (i: number) => {
    const it = items[i];
    onRemove(i);
    if (onRestore) setUndo({ key: it.key, index: i });
  };
  const hint = emptyText ?? `${noun}を追加`;
  const main = items[0];
  const thumbs = items.slice(1);

  return (
    <div className={`dropzone${dragging ? " is-dragging" : ""}${off ? " is-off" : ""}`} data-testid={testId ?? "dropzone"} data-aspect={aspect} aria-busy={busy || undefined} {...dnd}>
      <input id={mainId} ref={addInput} className="dz-file" type="file" accept={ACCEPT_ATTR} multiple={!single} disabled={off || (full && !single)} tabIndex={-1} aria-label={`${noun}を選ぶ`}
        onChange={(e) => { receive(e.target.files); reset(addInput.current); }} />
      <input ref={replaceInput} className="dz-file" type="file" accept={ACCEPT_ATTR} disabled={off} tabIndex={-1} aria-label={`${noun}を選び直す`}
        onChange={(e) => { receive(e.target.files, 0); reset(replaceInput.current); }} />
      {capture && <input ref={cameraInput} className="dz-file" type="file" accept="image/*" capture="environment" disabled={off || (full && !single)} tabIndex={-1} aria-label={`カメラで${noun}を撮る`}
        onChange={(e) => { receive(e.target.files, single && items.length > 0 ? 0 : undefined); reset(cameraInput.current); }} />}

      {!main ? (
        <button type="button" className="dropzone-empty image-tile-empty" disabled={off} onClick={() => addInput.current?.click()}>
          <CameraIcon />
          <strong>{hint}</strong>
          <span>{dragging ? "ここにドロップ" : "タップして選ぶ・ドラッグ＆ドロップ"}</span>
        </button>
      ) : (
        <div className="dropzone-main image-tile" data-key={main.key}>
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src={main.src} alt={main.alt} />
          {main.badge && <span className="tile-badge tile-new">{main.badge}</span>}
          {!single && <span className="tile-main">メイン</span>}
          <div className="dropzone-main-actions">
            <button type="button" className="dz-btn" disabled={off} onClick={() => replaceInput.current?.click()}>変更</button>
            <button type="button" className="dz-btn dz-danger" disabled={off} aria-label={`${label(0)}を削除`} onClick={() => remove(0)}>削除</button>
          </div>
        </div>
      )}
      {dragging && <div className="dropzone-veil" aria-hidden="true">ここにドロップして追加</div>}
      {busy && <div className="dropzone-busy" role="status">処理しています…</div>}

      {(thumbs.length > 0 || (main && !single && !full)) && (
        <ul className="dropzone-thumbs">
          {thumbs.map((t, k) => {
            const i = k + 1;
            return (
              <li key={t.key} className="image-tile dz-thumb" data-key={t.key}>
                <div className="dz-thumb-img">
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img src={t.src} alt={t.alt} />
                  {t.badge && <span className="tile-badge tile-new">{t.badge}</span>}
                  <button type="button" className="dz-x" disabled={off} aria-label={`${label(i)}を削除`} onClick={() => remove(i)}>×</button>
                </div>
                {onMove && (
                  <div className="dz-thumb-actions">
                    <button type="button" className="dz-btn" disabled={off} aria-label={`${label(i)}を前へ`} onClick={() => onMove(i, i - 1)}>←</button>
                    <button type="button" className="dz-btn" disabled={off || i === items.length - 1} aria-label={`${label(i)}を後ろへ`} onClick={() => onMove(i, i + 1)}>→</button>
                    <button type="button" className="dz-btn" disabled={off} aria-label={`${label(i)}をメインにする`} onClick={() => onMove(i, 0)}>★</button>
                  </div>
                )}
              </li>
            );
          })}
          {!full && !single && (
            <li className="dz-add-li">
              <button type="button" className="dz-add" disabled={off} onClick={() => addInput.current?.click()}>
                <PlusIcon /><span>追加</span>
              </button>
            </li>
          )}
        </ul>
      )}

      {capture && !off && !(full && !single) && (
        <button type="button" className="dz-camera" onClick={() => cameraInput.current?.click()}>カメラで撮る</button>
      )}
      {undo && onRestore && (
        <div className="dz-undo" role="status">
          <span>{noun}を削除しました。</span>
          <button type="button" className="dz-btn dz-link" onClick={() => { onRestore(undo.key, undo.index); setUndo(null); }}>元に戻す</button>
        </div>
      )}
    </div>
  );
}
