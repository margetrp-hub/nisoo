import { ArrowUpRight, Palette, Pencil, Plus, Search, Sparkles, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { VisualHistory } from '../../components/VisualHistory';
import { VisualReferenceLibrary } from '../../components/VisualReferenceLibrary';
import {
  apiRequest,
  collectionItems,
  type AppearanceLibrary,
  type JsonMap,
  type ModuleData,
  type PersonaVisualReference,
} from '../../lib/api';
import {
  CollapsiblePanel,
  EmptyState,
  enabled,
  filterSuggestions,
  handleSearchEscape,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  PersonaSelector,
  RecordRow,
  SectionTabs,
  text,
  useSessionState,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const APPEARANCE_TABS = new Set(['library', 'scenes']);

export function AppearanceModule({
  data,
  ctx,
  embedded = false,
}: {
  data: ModuleData;
  ctx: RenderContext;
  embedded?: boolean;
}) {
  const people = collectionItems<JsonMap>(data.personas);
  const appearanceLibraries = collectionItems<AppearanceLibrary>(data.appearanceLibraries);
  const visualReferences = collectionItems<PersonaVisualReference>(data.visualReferences);
  const visualScenes = collectionItems<JsonMap>(data.visualScenes);
  const selectedAppearanceLibraryId = text(data.selectedAppearanceLibraryId, '');
  const [embeddedTab, setEmbeddedTab] = useState<'library' | 'scenes'>('library');
  const active = embedded ? embeddedTab : APPEARANCE_TABS.has(ctx.tab) ? ctx.tab : 'library';

  const [uploadingReferences, setUploadingReferences] = useState(false);
  const [savingOutfitLength, setSavingOutfitLength] = useState(false);
  const [sceneCategoryFilter, setSceneCategoryFilter] = useState<'all' | 'both' | 'solo' | 'ensemble'>('all');
  const [sceneSearch, setSceneSearch] = useSessionState('nisoo:mod-scenes-q', '');
  const [sceneBusy, setSceneBusy] = useState(false);

  const activePersona = people.find((persona) => text(persona.id) === ctx.activePersonaId);
  const activePersonaName = text(activePersona?.name, ctx.activePersonaId || '当前角色');
  const selectedAppearanceLibrary = appearanceLibraries.find((library) => library.id === selectedAppearanceLibraryId);
  const referencePath = selectedAppearanceLibraryId
    ? `/api/v1/appearance-libraries/${encodeURIComponent(selectedAppearanceLibraryId)}/references`
    : '';

  const primaryRefCount = visualReferences.filter(
    (ref) => ref.isPrimary && ref.enabled !== false && ref.mediaType !== 'video',
  ).length;
  const animeStyleCount = visualReferences.filter(
    (ref) => (ref.category === 'style' || ref.mediaType === 'video') && ref.enabled !== false,
  ).length;

  const updateOutfitLength = async (outfitLength: 'auto' | 'short' | 'long') => {
    if (!selectedAppearanceLibraryId || savingOutfitLength) return;
    setSavingOutfitLength(true);
    try {
      await apiRequest(`/api/v1/appearance-libraries/${encodeURIComponent(selectedAppearanceLibraryId)}?namespace=default`, {
        method: 'PUT',
        body: JSON.stringify({ outfitLength }),
      });
      ctx.reload();
    } catch (cause) {
      ctx.notify?.(cause instanceof Error ? cause.message : '服装长度保存失败', true);
    } finally {
      setSavingOutfitLength(false);
    }
  };

  const uploadReferences = async (files: FileList, category = 'identity') => {
    if (!ctx.activePersonaId || !selectedAppearanceLibraryId) return;
    setUploadingReferences(true);
    let hasPrimary = visualReferences.some((reference) => reference.isPrimary);
    let uploaded = 0;
    try {
      for (const file of Array.from(files)) {
        const isVideo = file.type.startsWith('video/');
        const form = new FormData();
        form.append('file', file);
        form.append('category', isVideo ? 'style' : category);
        const makePrimary = !isVideo && category === 'identity' && !hasPrimary;
        form.append('isPrimary', String(makePrimary));
        form.append('label', file.name.replace(/\.[^.]+$/, ''));
        form.append(
          'promptNotes',
          isVideo
            ? '仅参考动作、镜头、光线、服装和氛围，不复制人物脸部、身份、声音或具体场景。'
            : category === 'identity'
              ? `身份参考：保留${activePersonaName}的脸型、五官、发型、发色和成年感；不复制真实人物身份。`
              : category === 'style'
                ? `2D二次元/风格锚图：用于二次元或插画风生图时锁定${activePersonaName}的发色、配饰与辨识度特征。`
                : `仅参考${({ outfit: '穿搭', scene: '场景', expression: '表情', makeup: '妆容', motion: '动作' } as Record<string, string>)[category] || '所选用途'}，保持当前外观库的主身份参考。`,
        );
        await apiRequest(referencePath, { method: 'POST', body: form });
        uploaded += 1;
        if (makePrimary) hasPrimary = true;
      }
      if (uploaded) {
        ctx.notify?.(`已上传 ${uploaded} 份外观参考素材。`);
      }
    } catch (cause) {
      ctx.notify?.(`${uploaded ? `已上传 ${uploaded} 项，其余未完成。` : ''}${cause instanceof Error ? cause.message : '参考素材导入失败'}`, true);
    } finally {
      if (uploaded) ctx.reload();
      setUploadingReferences(false);
    }
  };

  const assignAppearanceLibrary = async (personaId: string, libraryId: string) => {
    if (!personaId || !libraryId) return;
    try {
      await apiRequest(`/api/v1/personas/${encodeURIComponent(personaId)}/appearance-library?namespace=default`, {
        method: 'PUT',
        body: JSON.stringify({ libraryId }),
      });
      ctx.reload();
    } catch (cause) {
      ctx.notify?.(cause instanceof Error ? cause.message : '切换外观库失败', true);
    }
  };

  const createAppearanceLibrary = () =>
    ctx.openEditor(
      '新建外观库',
      {
        name: '',
        description: '供角色卡选择的共享外观库。',
        visualDescription: text(activePersona?.visualDescription, ''),
        facialAnchor: '',
        dailyMotifAnchor: '',
        videoMotionAnchor: '',
        outfitLength: 'auto',
        enabled: true,
      },
      '/api/v1/appearance-libraries?namespace=default',
      'POST',
    );

  const toggleScenePersonaScope = async (scene: JsonMap, personaId: string) => {
    if (sceneBusy) return;
    setSceneBusy(true);
    try {
      const current = Array.isArray(scene.personaIds) ? (scene.personaIds as string[]) : [];
      const next = current.includes(personaId)
        ? current.filter((id) => id !== personaId)
        : [...current, personaId];
      await apiRequest(`/api/v1/visual-scenes/${encodeURIComponent(itemId(scene))}?namespace=default`, {
        method: 'PUT',
        body: JSON.stringify({ personaIds: next }),
      });
      ctx.reload();
    } catch (cause) {
      ctx.notify?.(cause instanceof Error ? cause.message : '更新场景适用角色失败', true);
    } finally {
      setSceneBusy(false);
    }
  };

  const filteredScenes = visualScenes.filter((sc) => {
    const cat = text(sc.category, 'both');
    if (sceneCategoryFilter !== 'all' && cat !== sceneCategoryFilter) return false;
    const q = sceneSearch.trim().toLowerCase();
    if (!q) return true;
    const hay = [sc.name, sc.scenePrompt, sc.lightingHint, sc.tags]
      .map((item) => text(item, '').toLowerCase())
      .join(' ');
    return hay.includes(q);
  });

  const openCreateScene = () =>
    ctx.openEditor(
      '新增独立场景',
      {
        id: crypto.randomUUID(),
        name: '',
        category: 'both',
        scenePrompt: '',
        lightingHint: '',
        actionHint: '',
        cameraHint: '',
        moodHint: '',
        tags: [],
        personaIds: [],
        enabled: true,
        priority: 85,
      },
      '/api/v1/visual-scenes?namespace=default',
      'POST',
    );

  const body = (
    <>
      {embedded ? (
        <div className="ws-toolbar" style={{ marginBottom: 12 }}>
          <div className="ws-toolbar-group">
            <Button variant={active === 'library' ? 'primary' : 'ghost'} onClick={() => setEmbeddedTab('library')}>
              角色外观参考库（{visualReferences.length}）
            </Button>
            <Button variant={active === 'scenes' ? 'primary' : 'ghost'} onClick={() => setEmbeddedTab('scenes')}>
              独立场景库（{visualScenes.length}）
            </Button>
          </div>
          <div className="ws-toolbar-group">
            <span className={`ws-tag ${primaryRefCount > 0 && animeStyleCount > 0 ? 'is-ok' : 'is-accent'}`}>
              {primaryRefCount > 0 && animeStyleCount > 0 ? '写实 + 二次元双轨就绪' : '建议补齐主图与二次元锚图'}
            </span>
            {active === 'library' ? (
              <Button variant="primary" icon={<Plus size={15} />} onClick={createAppearanceLibrary}>
                新建外观库
              </Button>
            ) : (
              <Button variant="primary" icon={<Plus size={15} />} onClick={openCreateScene}>
                新增场景
              </Button>
            )}
          </div>
        </div>
      ) : null}

      {active === 'library' ? (
        <>
          <div className="ws-toolbar">
            <div className="ws-toolbar-group">
              <PersonaSelector data={data} ctx={ctx} />
              <span className="ws-tag is-accent">
                <Palette size={12} />
                当前外观：{selectedAppearanceLibrary?.name || '未绑定'}
              </span>
            </div>
            <div className="ws-toolbar-group">
              <span className="ws-tag is-ok">写实主图 {primaryRefCount}</span>
              <span className="ws-tag is-accent">二次元/风格锚图 {animeStyleCount}</span>
            </div>
          </div>

          <VisualReferenceLibrary
            personaId={ctx.activePersonaId}
            personaName={activePersonaName}
            libraries={appearanceLibraries}
            libraryId={selectedAppearanceLibraryId}
            onLibraryChange={(libraryId) => void assignAppearanceLibrary(ctx.activePersonaId, libraryId)}
            onCreateLibrary={createAppearanceLibrary}
            onEditLibrary={(library) =>
              ctx.openEditor(
                '编辑外观库',
                {
                  name: library.name || '',
                  description: library.description || '',
                  visualDescription: library.visualDescription || '',
                  facialAnchor: library.facialAnchor || '',
                  dailyMotifAnchor: library.dailyMotifAnchor || '',
                  videoMotionAnchor: library.videoMotionAnchor || '',
                  outfitLength: library.outfitLength || 'auto',
                  enabled: library.enabled !== false,
                },
                `/api/v1/appearance-libraries/${encodeURIComponent(library.id)}?namespace=default`,
              )
            }
            onOutfitLengthChange={updateOutfitLength}
            savingOutfitLength={savingOutfitLength}
            references={visualReferences}
            uploading={uploadingReferences}
            onUpload={uploadReferences}
            onEdit={(reference) =>
              ctx.openEditor('编辑外观参考', reference, `${referencePath}/${encodeURIComponent(reference.id)}?namespace=default`)
            }
            onSetPrimary={(reference) =>
              apiRequest(`${referencePath}/${encodeURIComponent(reference.id)}?namespace=default`, {
                method: 'PUT',
                body: JSON.stringify({ isPrimary: true, enabled: true }),
              }).then(ctx.reload)
            }
            onToggle={(reference) =>
              ctx.toggle(`${referencePath}/${encodeURIComponent(reference.id)}?namespace=default`, reference.enabled !== false)
            }
            onDelete={(reference) =>
              ctx.remove(
                `${referencePath}/${encodeURIComponent(reference.id)}?namespace=default`,
                selectedAppearanceLibrary?.personaCount && selectedAppearanceLibrary.personaCount > 1
                  ? `这个外观库正被 ${selectedAppearanceLibrary.personaCount} 个角色使用，删除素材会同时影响这些角色。确定删除吗？`
                  : '确定删除这份外观参考吗？',
              )
            }
          />

          <CollapsiblePanel title="近期视觉生成留痕" summaryMeta="按外观库版本回溯出图质量与重试情况">
            <VisualHistory libraryId={selectedAppearanceLibraryId} />
          </CollapsiblePanel>
        </>
      ) : null}

      {active === 'scenes' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="amber">
              <PanelHeading title="独立场景清单" />
              <div className="sticker-filter-bar" style={{ marginTop: 8 }}>
                <select
                  value={sceneCategoryFilter}
                  onChange={(e) => setSceneCategoryFilter(e.target.value as 'all' | 'both' | 'solo' | 'ensemble')}
                  aria-label="筛选场景类型"
                >
                  <option value="all">全部场景（{visualScenes.length}）</option>
                  <option value="both">单人/合影通用（{visualScenes.filter((s) => text(s.category, 'both') === 'both').length}）</option>
                  <option value="solo">仅单人日常（{visualScenes.filter((s) => text(s.category, 'both') === 'solo').length}）</option>
                  <option value="ensemble">仅团队合影（{visualScenes.filter((s) => text(s.category, 'both') === 'ensemble').length}）</option>
                </select>
                <label className="module-filter-bar" style={{ marginBottom: 0, flex: 1 }}>
                  <Search size={14} aria-hidden="true" />
                  <input
                    type="search"
                    value={sceneSearch}
                    onChange={(e) => setSceneSearch(e.target.value)}
                    onKeyDown={(e) => handleSearchEscape(e, () => setSceneSearch(''))}
                    placeholder="按场景名称 / 描述 / 标签过滤…"
                    aria-label="过滤独立场景"
                  />
                </label>
              </div>
              <div className="module-record-list" style={{ marginTop: 10 }}>
                {filteredScenes.map((sc) => {
                  const scId = itemId(sc);
                  const cat = text(sc.category, 'both');
                  const catLabel = cat === 'solo' ? '单人' : cat === 'ensemble' ? '合影' : '通用';
                  const scopedPersonas = Array.isArray(sc.personaIds) ? (sc.personaIds as string[]) : [];
                  return (
                    <div key={scId} className="ws-scene-item">
                      <RecordRow
                        item={sc}
                        title={`[${catLabel}] ${text(sc.name, scId)}`}
                        icon="sparkles"
                        detail={`${text(sc.scenePrompt, '')}${sc.lightingHint ? ` · 光影：${text(sc.lightingHint, '')}` : ''}`}
                        meta={[
                          scopedPersonas.length ? `限定角色：${scopedPersonas.join(', ')}` : '全员共享场景',
                          sc.cameraHint ? `构图：${text(sc.cameraHint, '')}` : '默认自然构图',
                          `优先级 ${text(sc.priority, '80')}`,
                        ]}
                        actions={
                          <>
                            <Button
                              variant="ghost"
                              icon={<Pencil size={14} />}
                              onClick={() =>
                                ctx.openEditor(
                                  `编辑场景 · ${text(sc.name)}`,
                                  sc,
                                  `/api/v1/visual-scenes/${encodeURIComponent(scId)}?namespace=default`,
                                )
                              }
                            >
                              编辑
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={() =>
                                ctx.toggle(`/api/v1/visual-scenes/${encodeURIComponent(scId)}?namespace=default`, enabled(sc.enabled))
                              }
                            >
                              {enabled(sc.enabled) ? '停用' : '启用'}
                            </Button>
                            <Button
                              variant="ghost"
                              icon={<Trash2 size={14} />}
                              aria-label={`删除场景 ${text(sc.name, scId)}`}
                              onClick={() =>
                                ctx.remove(`/api/v1/visual-scenes/${encodeURIComponent(scId)}?namespace=default`, '确定删除这个独立场景？')
                              }
                            />
                          </>
                        }
                      />
                      <div className="ws-scene-scope-bar">
                        <span>限定角色（不选即共享）：</span>
                        {people.map((p) => {
                          const pid = itemId(p);
                          const linked = scopedPersonas.includes(pid);
                          return (
                            <button
                              key={pid}
                              type="button"
                              disabled={sceneBusy}
                              className={`ws-scope-chip${linked ? ' is-active' : ''}`}
                              onClick={() => void toggleScenePersonaScope(sc, pid)}
                            >
                              {linked ? '✓ ' : ''}
                              {text(p.name, pid)}
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  );
                })}
              </div>
              {!filteredScenes.length ? (
                <EmptyState
                  illustration={visualScenes.length ? 'search' : 'empty'}
                  text={visualScenes.length ? '没有匹配的独立场景' : '暂无独立场景条目'}
                  suggestions={filterSuggestions(
                    sceneSearch,
                    visualScenes,
                    (sc) => `${text(sc.name, '')} ${text(sc.scenePrompt, '')} ${text(sc.tags, '')}`,
                    (sc) => text(sc.name, itemId(sc)),
                    (label) => {
                      setSceneCategoryFilter('all');
                      setSceneSearch(label);
                    },
                  )}
                  onClear={
                    sceneSearch || sceneCategoryFilter !== 'all'
                      ? () => {
                          setSceneCategoryFilter('all');
                          setSceneSearch('');
                        }
                      : undefined
                  }
                />
              ) : null}
            </Panel>
          }
          aside={
            <Panel accent="cyan">
              <PanelHeading title="场景分类分布" />
              <div className="bento-kv-list">
                <div className="bento-kv-row">
                  <span>单人/合影通用</span>
                  <strong className="tabular-nums">{visualScenes.filter((s) => text(s.category, 'both') === 'both').length} 个</strong>
                </div>
                <div className="bento-kv-row">
                  <span>仅单人日常</span>
                  <strong className="tabular-nums">{visualScenes.filter((s) => text(s.category, 'both') === 'solo').length} 个</strong>
                </div>
                <div className="bento-kv-row">
                  <span>仅团队合影</span>
                  <strong className="tabular-nums">{visualScenes.filter((s) => text(s.category, 'both') === 'ensemble').length} 个</strong>
                </div>
                <div className="bento-kv-row">
                  <span>已启用条目</span>
                  <strong className="tabular-nums">{visualScenes.filter((s) => enabled(s.enabled)).length} / {visualScenes.length}</strong>
                </div>
              </div>
              <p className="ws-policy-more">
                <Sparkles size={12} style={{ verticalAlign: '-2px', marginRight: 4 }} />
                建议为合影保持 6 个以上高对比光影场景，出图时会自动轮换构图。
              </p>
            </Panel>
          }
        />
      ) : null}
    </>
  );

  if (embedded) return body;

  return (
    <ModuleShell accent="rose">
      <WorkspaceHeader
        title="外观与场景"
        badge={
          <span className={`ws-header-badge ${primaryRefCount > 0 && animeStyleCount > 0 ? 'is-ok' : 'is-warn'}`}>
            {primaryRefCount > 0 && animeStyleCount > 0 ? '写实 + 二次元双轨已就绪' : '建议补齐写实主图与二次元锚图'}
          </span>
        }
        actions={
          <>
            <Button variant="ghost" icon={<ArrowUpRight size={14} />} onClick={() => ctx.onNavigate('roles', 'cards')}>
              角色卡
            </Button>
            <Button variant="ghost" icon={<ArrowUpRight size={14} />} onClick={() => ctx.onNavigate('assets', 'stickers')}>
              素材与生成
            </Button>
            {active === 'library' ? (
              <Button variant="primary" icon={<Plus size={15} />} onClick={createAppearanceLibrary}>
                新建外观库
              </Button>
            ) : (
              <Button variant="primary" icon={<Plus size={15} />} onClick={openCreateScene}>
                新增场景
              </Button>
            )}
          </>
        }
      />

      <MetricRail
        items={[
          { label: '共享外观库', value: number(appearanceLibraries.length), note: selectedAppearanceLibrary?.name || '未绑定' },
          {
            label: '写实身份主图',
            value: primaryRefCount > 0 ? '已锁定' : '待设置',
            tone: primaryRefCount > 0 ? 'ok' : 'warn',
            note: `${activePersonaName} · 共 ${number(visualReferences.length)} 份素材`,
          },
          {
            label: '二次元 / 风格锚图',
            value: `${number(animeStyleCount)} 张`,
            tone: animeStyleCount > 0 ? 'ok' : 'idle',
            note: '画风切换自动优先调用',
          },
          { label: '独立场景池', value: number(visualScenes.length), note: '单人 / 合影通用场景' },
        ]}
      />

      <SectionTabs
        label="外观与场景分类"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'library', label: '角色外观参考库', count: visualReferences.length },
          { id: 'scenes', label: '独立场景库', count: visualScenes.length },
        ]}
      />

      {body}
    </ModuleShell>
  );
}
