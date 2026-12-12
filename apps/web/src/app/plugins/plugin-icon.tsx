import { glyphs } from './icons';
import type { Listing } from './listing';

export default function PluginIcon({ item, size }: { item: Pick<Listing, 'icon' | 'tab' | 'name'>; size: number }) {
  const Glyph = item.tab === 'apps' ? null : glyphs[item.tab];
  return <span className="plugin-icon" data-tab={item.tab} style={{ width: size, height: size }}>
    {item.icon ? <img src={item.icon} width={size * 0.6} height={size * 0.6} alt=""/> : Glyph && <Glyph size={size * 0.5} aria-hidden="true"/>}
  </span>;
}
