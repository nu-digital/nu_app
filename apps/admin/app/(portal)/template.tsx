/** 画面遷移のたびに、メイン部分だけを短くフェードインさせる（ヘッダーは対象外。「視差効果を減らす」ではCSS側で無効）。 */
export default function PortalTemplate({ children }: { children: React.ReactNode }) {
  return <div className="route-fade">{children}</div>;
}
