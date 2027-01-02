import {
  ALL_BUNDLES,
  DEFAULT_BUNDLES,
  UiPopconfirm,
  UiTabs,
  type AppearanceBundleOption,
} from '@ai-design-system/react';
import { ChevronRight, RotateCcw } from 'lucide-react';
import { memo, useCallback, useMemo, useState } from 'react';
import type { BubbleAccentId, BubbleAccentOption } from '../../theme';
import { FONT_SIZE_OPTIONS, renderBundleCard } from './settingsCatalog';

export type SettingsAppearanceSectionProps = {
  mode: 'light' | 'dark';
  setMode: (mode: 'light' | 'dark') => void;
  fontSize: number;
  setFontSize: (size: 13 | 14 | 15 | 16) => void;
  densityId: 'comfortable' | 'compact';
  setDensity: (d: 'comfortable' | 'compact') => void;
  desktopLayout: 'islands' | 'classic' | 'inverted';
  setDesktopLayout: (l: 'islands' | 'classic' | 'inverted') => void;
  motionMode: 'system' | 'full' | 'reduced';
  setMotionMode: (m: 'system' | 'full' | 'reduced') => void;
  design: string;
  palette: string;
  pack?: string;
  applyBundle: (b: AppearanceBundleOption) => void;
  resetAppearance: () => void;
  bubbleAccentId: BubbleAccentId;
  bubbleAccents: readonly BubbleAccentOption[];
  onBubbleAccentChange: (id: BubbleAccentId) => void;
};

export const SettingsAppearanceSection = memo(function SettingsAppearanceSection({
  mode,
  setMode,
  fontSize,
  setFontSize,
  densityId,
  setDensity,
  desktopLayout,
  setDesktopLayout,
  motionMode,
  setMotionMode,
  design,
  palette,
  pack,
  applyBundle,
  resetAppearance,
  bubbleAccentId,
  bubbleAccents,
  onBubbleAccentChange,
}: SettingsAppearanceSectionProps) {
  const [moreThemesOpen, setMoreThemesOpen] = useState(false);
  const extraBundles = useMemo(
    () => ALL_BUNDLES.filter((b) => !DEFAULT_BUNDLES.some((d) => d.id === b.id)),
    [],
  );
  const isBundleActive = useCallback(
    (b: AppearanceBundleOption) => {
      if (pack && (pack === b.id || pack === b.packId)) return true;
      return b.design === design && b.palette === palette;
    },
    [design, pack, palette],
  );

  return (
                <div className="nisoo-settings-stack">
                  <div className="nisoo-settings-group-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                    <span>主题</span>
                    <UiPopconfirm
                      title="恢复默认外观？"
                      description="将重置色彩模式、主题风格、字号与工作台布局。"
                      confirmLabel="恢复默认"
                      cancelLabel="取消"
                      onConfirm={resetAppearance}
                      trigger={
                        <button
                          type="button"
                          className="nisoo-settings-adv-link"
                        >
                          <RotateCcw size={12.5} />
                          <span>恢复默认</span>
                        </button>
                      }
                    />
                  </div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>色彩模式</strong>
                        <small>切换浅色或深色界面</small>
                      </div>
                      <UiTabs
                        className="nisoo-settings-seg-tabs"
                        variant="segment"
                        size="sm"
                        hidePanels
                        label="色彩模式"
                        value={mode}
                        onValueChange={(next) => setMode(next as 'light' | 'dark')}
                        items={[
                          { value: 'light', label: '浅色' },
                          { value: 'dark', label: '深色' },
                        ]}
                      />
                    </div>

                    <span className="nisoo-settings-divider" />

                    <div className="nisoo-theme-grid" role="group" aria-label="主推视觉风格">
                      {DEFAULT_BUNDLES.map((b) =>
                        renderBundleCard(b, isBundleActive(b), () => applyBundle(b)),
                      )}
                    </div>

                    {extraBundles.length > 0 ? (
                      <>
                        <button
                          type="button"
                          className={`nisoo-settings-adv-link${moreThemesOpen ? ' is-open' : ''}`}
                          aria-expanded={moreThemesOpen}
                          onClick={() => setMoreThemesOpen((v) => !v)}
                        >
                          <span>更多风格（{extraBundles.length}）</span>
                          <ChevronRight size={14} className="nisoo-settings-adv-chevron" />
                        </button>
                        {moreThemesOpen ? (
                          <div className="nisoo-theme-grid" role="group" aria-label="扩展视觉风格">
                            {extraBundles.map((b) =>
                              renderBundleCard(b, isBundleActive(b), () => applyBundle(b)),
                            )}
                          </div>
                        ) : null}
                      </>
                    ) : null}
                  </div>

                  <div className="nisoo-settings-group-label">排版</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>字体大小</strong>
                        <small>全局正文与对话文字基准字号</small>
                      </div>
                      <UiTabs
                        className="nisoo-settings-seg-tabs"
                        variant="segment"
                        size="sm"
                        hidePanels
                        label="字体大小"
                        value={String(fontSize)}
                        onValueChange={(next) => {
                          const opt = FONT_SIZE_OPTIONS.find((item) => String(item.value) === next);
                          if (opt) setFontSize(opt.value);
                        }}
                        items={FONT_SIZE_OPTIONS.map((opt) => ({
                          value: String(opt.value),
                          label: opt.label,
                        }))}
                      />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>界面密度</strong>
                        <small>调整列表间距与信息紧凑程度</small>
                      </div>
                      <UiTabs
                        className="nisoo-settings-seg-tabs"
                        variant="segment"
                        size="sm"
                        hidePanels
                        label="界面密度"
                        value={densityId}
                        onValueChange={(next) => setDensity(next as 'comfortable' | 'compact')}
                        items={[
                          { value: 'comfortable', label: '舒适' },
                          { value: 'compact', label: '紧凑' },
                        ]}
                      />
                    </div>
                  </div>

                  <div className="nisoo-settings-group-label">工作台</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>工作台布局</strong>
                        <small>切换岛屿浮卡、经典贴边或高对比反衬容器</small>
                      </div>
                      <UiTabs
                        className="nisoo-settings-seg-tabs"
                        variant="segment"
                        size="sm"
                        hidePanels
                        label="工作台布局"
                        value={desktopLayout}
                        onValueChange={(next) => setDesktopLayout(next as 'islands' | 'classic' | 'inverted')}
                        items={[
                          { value: 'islands', label: '岛屿' },
                          { value: 'classic', label: '经典' },
                          { value: 'inverted', label: '反衬' },
                        ]}
                      />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>界面动效</strong>
                        <small>零动效可获得瞬时原生响应手感</small>
                      </div>
                      <UiTabs
                        className="nisoo-settings-seg-tabs"
                        variant="segment"
                        size="sm"
                        hidePanels
                        label="界面动效"
                        value={motionMode}
                        onValueChange={(next) => setMotionMode(next as 'system' | 'full' | 'reduced')}
                        items={[
                          { value: 'system', label: '跟随系统' },
                          { value: 'full', label: '完整' },
                          { value: 'reduced', label: '零动效' },
                        ]}
                      />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>气泡颜色</strong>
                        <small>调整你发出的消息气泡强调色</small>
                      </div>
                      <div className="nisoo-swatch-row" role="group" aria-label="气泡颜色选择">
                        {bubbleAccents.map((item) => (
                          <button
                            key={item.id}
                            type="button"
                            className={`nisoo-swatch-dot${bubbleAccentId === item.id ? ' is-active' : ''}`}
                            style={{ backgroundColor: item.swatch }}
                            onClick={() => onBubbleAccentChange(item.id)}
                            title={item.label}
                            aria-label={`气泡颜色：${item.label}`}
                            aria-pressed={bubbleAccentId === item.id}
                          />
                        ))}
                      </div>
                    </div>
                  </div>
                </div>
  );
});
