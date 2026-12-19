import { ArrowUpRight, Film, Image as ImageIcon, Music, Plus, Search, Smile, Trash2, Upload, X } from 'lucide-react';
import { useEffect, useState, type ChangeEvent, type FormEvent } from 'react';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { apiRequest, collectionItems, type JsonMap, type ModuleData } from '../../lib/api';
import { MediaModule } from './MediaModule';
import {
  EmptyState,
  filterSuggestions,
  handleSearchEscape,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  RecordRow,
  SectionTabs,
  text,
  useSessionState,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const ASSET_TABS = new Set(['stickers', 'presets', 'generation', 'history']);

function presetSongStyleLabel(raw: string) {
  switch (raw.toLowerCase()) {
    case 'pop':
      return '流行';
    case 'sweet':
      return '甜美情歌';
    case 'lullaby':
      return '晚安哄睡';
    case 'ancient':
      return '古风国风';
    case 'dj':
      return '动感节拍';
    case 'folk':
      return '民谣清唱';
    case 'douyin':
      return '热门热歌';
    default:
      return raw || '流行';
  }
}

export function AssetsModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const people = collectionItems<JsonMap>(data.personas);
  const stickers = collectionItems<JsonMap>(data.stickers);
  const presetPhotos = collectionItems<JsonMap>(data.presetPhotos);
  const presetVideos = collectionItems<JsonMap>(data.presetVideos);
  const presetSongs = collectionItems<JsonMap>(data.presetSongs);
  const visualHistory = collectionItems<JsonMap>(data.visualHistory);
  const active = ASSET_TABS.has(ctx.tab)
    ? ctx.tab
    : ctx.tab === 'photos' || ctx.tab === 'videos' || ctx.tab === 'songs'
      ? 'presets'
      : 'stickers';
  const [presetKind, setPresetKind] = useState<'photos' | 'videos' | 'songs'>(
    ctx.tab === 'videos' ? 'videos' : ctx.tab === 'songs' ? 'songs' : 'photos',
  );

  useEffect(() => {
    if (ctx.tab === 'photos' || ctx.tab === 'videos' || ctx.tab === 'songs') {
      setPresetKind(ctx.tab);
    }
  }, [ctx.tab]);

  // Stickers state
  const [stickerPersonaId, setStickerPersonaId] = useState('common');
  const [stickerEmotion, setStickerEmotion] = useState('开心');
  const [stickerLabel, setStickerLabel] = useState('');
  const [stickerTags, setStickerTags] = useState('');
  const [stickerDataUri, setStickerDataUri] = useState('');
  const [stickerFileName, setStickerFileName] = useState('');
  const [stickerBusy, setStickerBusy] = useState(false);
  const [stickerNotice, setStickerNotice] = useState('');
  const [stickerPersonaFilter, setStickerPersonaFilter] = useState('all');
  const [stickerQuery, setStickerQuery] = useSessionState('nisoo:mod-stickers-q', '');

  // Preset photos state
  const [photoPersonaId, setPhotoPersonaId] = useState(ctx.activePersonaId || '*');
  const [photoTitle, setPhotoTitle] = useState('');
  const [photoScene, setPhotoScene] = useState('portrait');
  const [photoTriggers, setPhotoTriggers] = useState('');
  const [photoFile, setPhotoFile] = useState<File | null>(null);
  const [photoPreviewUrl, setPhotoPreviewUrl] = useState('');
  const [photoBusy, setPhotoBusy] = useState(false);

  useEffect(() => {
    if (!photoFile) {
      setPhotoPreviewUrl('');
      return undefined;
    }
    const url = URL.createObjectURL(photoFile);
    setPhotoPreviewUrl(url);
    return () => URL.revokeObjectURL(url);
  }, [photoFile]);
  const [photoNotice, setPhotoNotice] = useState('');
  const [photoFilter, setPhotoFilter] = useState('all');

  // Preset videos state
  const [videoPersonaId, setVideoPersonaId] = useState(ctx.activePersonaId || '*');
  const [videoTitle, setVideoTitle] = useState('');
  const [videoScene, setVideoScene] = useState('showcase');
  const [videoTriggers, setVideoTriggers] = useState('');
  const [videoFile, setVideoFile] = useState<File | null>(null);
  const [videoBusy, setVideoBusy] = useState(false);
  const [videoNotice, setVideoNotice] = useState('');
  const [videoFilter, setVideoFilter] = useState('all');

  // Preset songs state
  const [songPersonaId, setSongPersonaId] = useState(ctx.activePersonaId || 'aqi');
  const [songTitle, setSongTitle] = useState('');
  const [songStyle, setSongStyle] = useState('pop');
  const [songTriggers, setSongTriggers] = useState('');
  const [songCaption, setSongCaption] = useState('');
  const [songStartSec, setSongStartSec] = useState('0');
  const [songClipSec, setSongClipSec] = useState('20');
  const [songFile, setSongFile] = useState<File | null>(null);
  const [songBusy, setSongBusy] = useState(false);
  const [songNotice, setSongNotice] = useState('');
  const [songFilter, setSongFilter] = useState('all');

  const ownerNameOf = (pid: string, commonLabel = '公共通用') => {
    if (!pid || pid === '*' || pid === 'common') return commonLabel;
    return text(people.find((p) => itemId(p) === pid)?.name, pid);
  };

  const handleStickerFile = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    if (!file) return;
    setStickerNotice('');
    if (file.size > 5 * 1024 * 1024) {
      setStickerNotice('表情包文件不能超过 5MB。');
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === 'string') {
        setStickerDataUri(reader.result);
        setStickerFileName(file.name);
        if (!stickerLabel.trim()) {
          setStickerLabel(file.name.replace(/\.[^.]+$/, ''));
        }
      }
    };
    reader.onerror = () => setStickerNotice('读取图片文件失败，请重试。');
    reader.readAsDataURL(file);
  };

  const submitSticker = async (event: FormEvent) => {
    event.preventDefault();
    if (!stickerDataUri || stickerBusy) return;
    setStickerBusy(true);
    setStickerNotice('');
    try {
      const tags = stickerTags.split(/[,，\s]+/).map((item) => item.trim()).filter(Boolean);
      await apiRequest('/api/v1/stickers', {
        method: 'POST',
        body: JSON.stringify({
          personaId: stickerPersonaId.trim() || 'common',
          emotion: stickerEmotion.trim() || '开心',
          label: stickerLabel.trim() || '自定义表情包',
          tags,
          dataUri: stickerDataUri,
          source: 'webui',
        }),
      });
      setStickerDataUri('');
      setStickerFileName('');
      setStickerLabel('');
      setStickerTags('');
      setStickerNotice('表情包已入库，聊天时会自动按情绪与标签命中。');
      ctx.reload();
    } catch (cause) {
      setStickerNotice(cause instanceof Error ? cause.message : '上传表情包失败');
    } finally {
      setStickerBusy(false);
    }
  };

  const submitPresetPhoto = async (event: FormEvent) => {
    event.preventDefault();
    if (!photoFile || photoBusy) return;
    setPhotoBusy(true);
    setPhotoNotice('');
    try {
      const form = new FormData();
      form.append('personaId', photoPersonaId || ctx.activePersonaId || '*');
      form.append('title', photoTitle.trim() || photoFile.name.replace(/\.[^.]+$/, ''));
      form.append('scene', photoScene.trim() || 'portrait');
      form.append('triggers', photoTriggers.trim());
      form.append('file', photoFile);
      await apiRequest('/api/v1/preset-photos', { method: 'POST', body: form });
      setPhotoFile(null);
      setPhotoTitle('');
      setPhotoTriggers('');
      setPhotoNotice('预置艺术照已上传，后续聊天可直接零延迟命中复用。');
      ctx.reload();
    } catch (cause) {
      setPhotoNotice(cause instanceof Error ? cause.message : '上传预置照片失败');
    } finally {
      setPhotoBusy(false);
    }
  };

  const submitPresetVideo = async (event: FormEvent) => {
    event.preventDefault();
    if (!videoFile || videoBusy) return;
    setVideoBusy(true);
    setVideoNotice('');
    try {
      const form = new FormData();
      form.append('personaId', videoPersonaId || ctx.activePersonaId || '*');
      form.append('title', videoTitle.trim() || videoFile.name.replace(/\.[^.]+$/, ''));
      form.append('scene', videoScene.trim() || 'showcase');
      form.append('triggers', videoTriggers.trim());
      form.append('file', videoFile);
      await apiRequest('/api/v1/preset-videos', { method: 'POST', body: form });
      setVideoFile(null);
      setVideoTitle('');
      setVideoTriggers('');
      setVideoNotice('预置视频已上传，点播或超时兜底时可即时发送。');
      ctx.reload();
    } catch (cause) {
      setVideoNotice(cause instanceof Error ? cause.message : '上传预置视频失败');
    } finally {
      setVideoBusy(false);
    }
  };

  const submitPresetSong = async (event: FormEvent) => {
    event.preventDefault();
    if (!songFile || songBusy) return;
    setSongBusy(true);
    setSongNotice('');
    try {
      const form = new FormData();
      form.append('personaId', songPersonaId || ctx.activePersonaId || 'aqi');
      form.append('title', songTitle.trim() || songFile.name.replace(/\.[^.]+$/, ''));
      form.append('style', songStyle || 'pop');
      form.append('triggers', songTriggers.trim());
      form.append('caption', songCaption.trim());
      form.append('startSeconds', songStartSec.trim() || '0');
      form.append('clipSeconds', songClipSec.trim() || '20');
      form.append('file', songFile);
      await apiRequest('/api/v1/preset-songs', { method: 'POST', body: form });
      setSongFile(null);
      setSongTitle('');
      setSongTriggers('');
      setSongCaption('');
      setSongNotice('角色歌曲已入库，聊天说「唱一首XX / 语音来唱个歌」即可秒发真唱语音条。');
      ctx.reload();
    } catch (cause) {
      setSongNotice(cause instanceof Error ? cause.message : '上传角色歌曲失败');
    } finally {
      setSongBusy(false);
    }
  };

  const filteredStickers = stickers.filter((item) => {
    const pid = text(item.personaId, 'common');
    if (stickerPersonaFilter !== 'all' && pid !== stickerPersonaFilter) return false;
    if (stickerQuery.trim()) {
      const q = stickerQuery.trim().toLowerCase();
      const hay = `${text(item.emotion, '')} ${text(item.label, '')} ${text(item.tags, '')}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  const filteredPhotos = presetPhotos.filter((item) => photoFilter === 'all' || text(item.personaId, '*') === photoFilter);
  const filteredVideos = presetVideos.filter((item) => videoFilter === 'all' || text(item.personaId, '*') === videoFilter);
  const filteredSongs = presetSongs.filter((item) => songFilter === 'all' || text(item.personaId, '*') === songFilter);

  return (
    <ModuleShell accent="cyan">
      <WorkspaceHeader
        title="素材与生成"
        actions={
          <>
            <Button variant="ghost" icon={<ArrowUpRight size={14} />} onClick={() => ctx.onNavigate('roles', 'appearance')}>
              角色外观
            </Button>
            <Button variant="ghost" icon={<ArrowUpRight size={14} />} onClick={() => ctx.onNavigate('roles', 'voice')}>
              角色声音
            </Button>
          </>
        }
      />

      <MetricRail
        items={[
          { label: '表情包库', value: number(stickers.length), note: '按情绪与关键词自动配图' },
          {
            label: '预置素材库',
            value: number(presetPhotos.length + presetVideos.length + presetSongs.length),
            note: `图 ${number(presetPhotos.length)} · 视频 ${number(presetVideos.length)} · 歌 ${number(presetSongs.length)}`,
          },
          { label: '近期视觉记录', value: number(visualHistory.length), note: '最近生图与生视频历史' },
          { label: '可用角色', value: number(people.length), note: '支持公共与角色专属分配' },
        ]}
      />

      <SectionTabs
        label="素材与生成分类"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'stickers', label: '表情', count: stickers.length },
          { id: 'presets', label: '预置素材', count: presetPhotos.length + presetVideos.length + presetSongs.length },
          { id: 'generation', label: '生成与额度' },
          { id: 'history', label: '视觉历史', count: visualHistory.length },
        ]}
      />

      {active === 'stickers' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="cyan">
              <PanelHeading title="表情包图库" />
              <div className="sticker-filter-bar">
                <select value={stickerPersonaFilter} onChange={(e) => setStickerPersonaFilter(e.target.value)} aria-label="筛选角色">
                  <option value="all">全部角色与公共（{stickers.length}）</option>
                  <option value="common">仅公共梗图（{stickers.filter((s) => text(s.personaId, 'common') === 'common').length}）</option>
                  {people.map((persona) => (
                    <option key={itemId(persona)} value={itemId(persona)}>
                      {text(persona.name, itemId(persona))}
                    </option>
                  ))}
                </select>
                <label className="module-filter-bar" style={{ marginBottom: 0, flex: 1 }}>
                  <Search size={14} aria-hidden="true" />
                  <input
                    type="search"
                    value={stickerQuery}
                    onChange={(e) => setStickerQuery(e.target.value)}
                    onKeyDown={(e) => handleSearchEscape(e, () => setStickerQuery(''))}
                    placeholder="按情绪 / 标题 / 关键词过滤…"
                    aria-label="过滤表情包"
                  />
                </label>
              </div>
              <div className="sticker-grid">
                {filteredStickers.map((sticker) => {
                  const sid = itemId(sticker);
                  const pid = text(sticker.personaId, 'common');
                  const url = text(sticker.contentUrl, '');
                  return (
                    <article className="sticker-card" key={sid}>
                      <div className="sticker-thumb">
                        {url ? <img src={url} alt={text(sticker.label, sid)} loading="lazy" /> : <Smile size={24} />}
                      </div>
                      <div className="sticker-card-body">
                        <strong>{text(sticker.label, sid)}</strong>
                        <span>
                          {ownerNameOf(pid, '公共梗图')} · {text(sticker.emotion, '通用')}
                        </span>
                        <small>
                          使用 {number(sticker.usageCount)} 次 · {text(sticker.tags, '无附加词')}
                        </small>
                      </div>
                      <Button
                        variant="ghost"
                        icon={<Trash2 size={14} />}
                        aria-label="删除表情包"
                        title="删除表情包"
                        onClick={() =>
                          ctx.remove(`/api/v1/stickers/${encodeURIComponent(sid)}`, `确定删除表情包「${text(sticker.label, sid)}」？`)
                        }
                      />
                    </article>
                  );
                })}
              </div>
              {!filteredStickers.length ? (
                <EmptyState
                  illustration={stickers.length ? 'search' : 'empty'}
                  text={stickers.length ? '没有匹配的表情包' : '暂无表情包'}
                  suggestions={filterSuggestions(
                    stickerQuery,
                    stickers,
                    (s) => `${text(s.emotion, '')} ${text(s.label, '')} ${text(s.tags, '')}`,
                    (s) => text(s.label, text(s.emotion, itemId(s))),
                    (label) => {
                      setStickerPersonaFilter('all');
                      setStickerQuery(label);
                    },
                  )}
                  onClear={
                    stickerQuery || stickerPersonaFilter !== 'all'
                      ? () => {
                          setStickerPersonaFilter('all');
                          setStickerQuery('');
                        }
                      : undefined
                  }
                />
              ) : null}
            </Panel>
          }
          aside={
            <Panel accent="cyan">
              <PanelHeading title="上传新表情包" description="PNG / JPG / WebP / GIF · 最大 5MB" />
              <form className="ws-vertical-form" onSubmit={submitSticker}>
                <label>
                  <span>归属角色</span>
                  <select value={stickerPersonaId} onChange={(e) => setStickerPersonaId(e.target.value)}>
                    <option value="common">公共梗图（全角色通用）</option>
                    {people.map((persona) => (
                      <option key={itemId(persona)} value={itemId(persona)}>
                        {text(persona.name, itemId(persona))}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  <span>情绪标签</span>
                  <input type="text" value={stickerEmotion} onChange={(e) => setStickerEmotion(e.target.value)} placeholder="如：开心、吃瓜、无奈、贴贴" />
                </label>
                <label>
                  <span>表情标题</span>
                  <input type="text" value={stickerLabel} onChange={(e) => setStickerLabel(e.target.value)} placeholder="如：已老实求放过" />
                </label>
                <label>
                  <span>匹配关键词（逗号分隔）</span>
                  <input type="text" value={stickerTags} onChange={(e) => setStickerTags(e.target.value)} placeholder="摸鱼, 困了, 打卡" />
                </label>
                <label className="sticker-file-picker">
                  <Upload size={14} />
                  <span>{stickerFileName || '选择图片文件'}</span>
                  <input type="file" accept="image/png,image/jpeg,image/webp,image/gif" onChange={handleStickerFile} />
                </label>
                {stickerDataUri ? (
                  <div className="ws-upload-preview">
                    <img src={stickerDataUri} alt="待上传表情预览" />
                    <div className="ws-upload-preview-meta">
                      <strong>{stickerFileName || '已选择图片'}</strong>
                      <small>预览无误后点击下方按钮入库</small>
                    </div>
                    <button
                      type="button"
                      className="ws-icon-clear"
                      aria-label="移除待上传图片"
                      onClick={() => {
                        setStickerDataUri('');
                        setStickerFileName('');
                      }}
                    >
                      <X size={14} />
                    </button>
                  </div>
                ) : null}
                <Button type="submit" variant="primary" icon={<Plus size={14} />} disabled={stickerBusy || !stickerDataUri}>
                  {stickerBusy ? '上传中…' : '上传并启用'}
                </Button>
                {stickerNotice ? <p className="module-inline-note">{stickerNotice}</p> : null}
              </form>
            </Panel>
          }
        />
      ) : null}

      {active === 'presets' ? (
        <div className="ws-toolbar" style={{ marginBottom: 12 }}>
          <div className="ws-toolbar-group">
            <Button variant={presetKind === 'photos' ? 'primary' : 'ghost'} icon={<ImageIcon size={14} />} onClick={() => setPresetKind('photos')}>
              预置艺术照（{presetPhotos.length}）
            </Button>
            <Button variant={presetKind === 'videos' ? 'primary' : 'ghost'} icon={<Film size={14} />} onClick={() => setPresetKind('videos')}>
              预置视频（{presetVideos.length}）
            </Button>
            <Button variant={presetKind === 'songs' ? 'primary' : 'ghost'} icon={<Music size={14} />} onClick={() => setPresetKind('songs')}>
              角色真唱歌单（{presetSongs.length}）
            </Button>
          </div>
          <span className="ws-tag">命中触发词零延迟直发</span>
        </div>
      ) : null}

      {active === 'presets' && presetKind === 'photos' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="rose">
              <PanelHeading title="预置艺术照 / 存货库" />
              <div className="sticker-filter-bar">
                <select value={photoFilter} onChange={(e) => setPhotoFilter(e.target.value)} aria-label="按角色筛选预置照">
                  <option value="all">全部角色（{presetPhotos.length}）</option>
                  <option value="*">公共通用（{presetPhotos.filter((p) => text(p.personaId, '*') === '*').length}）</option>
                  {people.map((p) => (
                    <option key={itemId(p)} value={itemId(p)}>
                      {text(p.name, itemId(p))}
                    </option>
                  ))}
                </select>
              </div>
              <div className="sticker-grid">
                {filteredPhotos.map((photo) => {
                  const pid = text(photo.personaId, '*');
                  const phId = itemId(photo);
                  const mediaUrl =
                    text(photo.contentUrl, '') ||
                    (text(photo.storageName, '') ? `/api/v1/companion/media/${encodeURIComponent(text(photo.storageName, ''))}` : '');
                  return (
                    <article className="sticker-card" key={phId}>
                      <div className="sticker-thumb">
                        {mediaUrl ? <img src={mediaUrl} alt={text(photo.title, phId)} loading="lazy" /> : <ImageIcon size={24} />}
                      </div>
                      <div className="sticker-card-body">
                        <strong>{text(photo.title, phId)}</strong>
                        <span>
                          {ownerNameOf(pid)} · {text(photo.scene, 'portrait')}
                        </span>
                        <small>
                          使用 {number(photo.usageCount)} 次 · {text(photo.triggers, '无触发词')}
                        </small>
                      </div>
                      <Button
                        variant="ghost"
                        icon={<Trash2 size={14} />}
                        aria-label="删除预置照"
                        onClick={() =>
                          ctx.remove(`/api/v1/preset-photos/${encodeURIComponent(phId)}`, `确定删除预置照片「${text(photo.title, phId)}」？`)
                        }
                      />
                    </article>
                  );
                })}
              </div>
              {!filteredPhotos.length ? <EmptyState text="暂无预置艺术照。" /> : null}
            </Panel>
          }
          aside={
            <Panel accent="rose">
              <PanelHeading title="上传预置艺术照" description="PNG / JPG / WebP" />
              <form className="ws-vertical-form" onSubmit={submitPresetPhoto}>
                <label>
                  <span>归属角色</span>
                  <select value={photoPersonaId} onChange={(e) => setPhotoPersonaId(e.target.value)}>
                    <option value="*">公共通用（*）</option>
                    {people.map((persona) => (
                      <option key={itemId(persona)} value={itemId(persona)}>
                        {text(persona.name, itemId(persona))}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  <span>标题</span>
                  <input type="text" value={photoTitle} onChange={(e) => setPhotoTitle(e.target.value)} placeholder="如：晚霞露台照" />
                </label>
                <label>
                  <span>场景分类</span>
                  <input type="text" value={photoScene} onChange={(e) => setPhotoScene(e.target.value)} placeholder="如：portrait / chibi / anime" />
                </label>
                <label>
                  <span>触发关键词（逗号分隔）</span>
                  <input type="text" value={photoTriggers} onChange={(e) => setPhotoTriggers(e.target.value)} placeholder="露台, 夕阳, 自拍" />
                </label>
                <label className="sticker-file-picker">
                  <Upload size={14} />
                  <span>{photoFile ? photoFile.name : '选择 PNG/JPG/WebP'}</span>
                  <input type="file" accept="image/png,image/jpeg,image/webp" onChange={(e) => setPhotoFile(e.target.files?.[0] || null)} />
                </label>
                {photoPreviewUrl && photoFile ? (
                  <div className="ws-upload-preview">
                    <img src={photoPreviewUrl} alt="待上传艺术照预览" />
                    <div className="ws-upload-preview-meta">
                      <strong>{photoFile.name}</strong>
                      <small>{(photoFile.size / 1024).toFixed(1)} KB</small>
                    </div>
                    <button type="button" className="ws-icon-clear" aria-label="移除待上传照片" onClick={() => setPhotoFile(null)}>
                      <X size={14} />
                    </button>
                  </div>
                ) : null}
                <Button type="submit" variant="primary" icon={<Plus size={14} />} disabled={photoBusy || !photoFile}>
                  {photoBusy ? '上传中…' : '上传预置照'}
                </Button>
                {photoNotice ? <p className="module-inline-note">{photoNotice}</p> : null}
              </form>
            </Panel>
          }
        />
      ) : null}

      {active === 'presets' && presetKind === 'videos' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="amber">
              <PanelHeading title="预置常用视频" />
              <div className="sticker-filter-bar">
                <select value={videoFilter} onChange={(e) => setVideoFilter(e.target.value)} aria-label="按角色筛选预置视频">
                  <option value="all">全部角色（{presetVideos.length}）</option>
                  <option value="*">公共通用（{presetVideos.filter((v) => text(v.personaId, '*') === '*').length}）</option>
                  {people.map((p) => (
                    <option key={itemId(p)} value={itemId(p)}>
                      {text(p.name, itemId(p))}
                    </option>
                  ))}
                </select>
              </div>
              <div className="module-record-list">
                {filteredVideos.map((vid) => {
                  const vidId = itemId(vid);
                  const pid = text(vid.personaId, '*');
                  const mediaUrl =
                    text(vid.contentUrl, '') ||
                    (text(vid.storageName, '') ? `/api/v1/companion/media/${encodeURIComponent(text(vid.storageName, ''))}` : '');
                  return (
                    <RecordRow
                      key={vidId}
                      item={vid}
                      title={text(vid.title, vidId)}
                      icon="sparkles"
                      detail={`${ownerNameOf(pid)} · 场景 ${text(vid.scene, 'showcase')} · ${text(vid.caption, '无默认配文')}`}
                      meta={[`使用 ${number(vid.usageCount)} 次`, `触发 ${text(vid.triggers, '无')}`, text(vid.mimeType, 'video/mp4')]}
                      actions={
                        <>
                          {mediaUrl ? (
                            <a href={mediaUrl} target="_blank" rel="noreferrer" className="ws-link-btn">
                              <Film size={13} /> 预览视频
                            </a>
                          ) : null}
                          <Button
                            variant="ghost"
                            icon={<Trash2 size={14} />}
                            aria-label="删除预置视频"
                            onClick={() =>
                              ctx.remove(`/api/v1/preset-videos/${encodeURIComponent(vidId)}`, `确定删除预置视频「${text(vid.title, vidId)}」？`)
                            }
                          />
                        </>
                      }
                    />
                  );
                })}
              </div>
              {!filteredVideos.length ? <EmptyState text="暂无预置常用视频。" /> : null}
            </Panel>
          }
          aside={
            <Panel accent="amber">
              <PanelHeading title="上传预置视频" description="MP4 / MOV / WebM" />
              <form className="ws-vertical-form" onSubmit={submitPresetVideo}>
                <label>
                  <span>归属角色</span>
                  <select value={videoPersonaId} onChange={(e) => setVideoPersonaId(e.target.value)}>
                    <option value="*">公共通用（*）</option>
                    {people.map((persona) => (
                      <option key={itemId(persona)} value={itemId(persona)}>
                        {text(persona.name, itemId(persona))}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  <span>视频标题</span>
                  <input type="text" value={videoTitle} onChange={(e) => setVideoTitle(e.target.value)} placeholder="如：晚安转场" />
                </label>
                <label>
                  <span>场景标识</span>
                  <input type="text" value={videoScene} onChange={(e) => setVideoScene(e.target.value)} placeholder="如：showcase / dance" />
                </label>
                <label>
                  <span>触发关键词（逗号分隔）</span>
                  <input type="text" value={videoTriggers} onChange={(e) => setVideoTriggers(e.target.value)} placeholder="跳舞, 晚安视频" />
                </label>
                <label className="sticker-file-picker">
                  <Upload size={14} />
                  <span>{videoFile ? videoFile.name : '选择 MP4/MOV/WebM'}</span>
                  <input type="file" accept="video/mp4,video/quicktime,video/webm" onChange={(e) => setVideoFile(e.target.files?.[0] || null)} />
                </label>
                <Button type="submit" variant="primary" icon={<Plus size={14} />} disabled={videoBusy || !videoFile}>
                  {videoBusy ? '上传中…' : '上传预置视频'}
                </Button>
                {videoNotice ? <p className="module-inline-note">{videoNotice}</p> : null}
              </form>
            </Panel>
          }
        />
      ) : null}

      {active === 'presets' && presetKind === 'songs' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <Panel accent="rose">
              <PanelHeading title="角色真唱歌单" />
              <div className="sticker-filter-bar">
                <select value={songFilter} onChange={(e) => setSongFilter(e.target.value)} aria-label="按角色筛选歌单">
                  <option value="all">全部角色（{presetSongs.length}）</option>
                  <option value="*">公共通用（{presetSongs.filter((s) => text(s.personaId, '*') === '*').length}）</option>
                  {people.map((p) => (
                    <option key={itemId(p)} value={itemId(p)}>
                      {text(p.name, itemId(p))}
                    </option>
                  ))}
                </select>
              </div>
              <div className="module-record-list">
                {filteredSongs.map((song) => {
                  const songId = itemId(song);
                  const pid = text(song.personaId, '*');
                  const mediaUrl =
                    text(song.contentUrl, '') ||
                    (text(song.storageName, '') ? `/api/v1/companion/media/${encodeURIComponent(text(song.storageName, ''))}` : '');
                  return (
                    <RecordRow
                      key={songId}
                      item={song}
                      title={text(song.title, songId)}
                      icon="sparkles"
                      detail={`${ownerNameOf(pid)} · ${presetSongStyleLabel(text(song.style, 'pop'))} · ${text(song.caption, '自动按人设配文')}`}
                      meta={[`点播 ${number(song.usageCount)} 次`, `触发 ${text(song.triggers, '无')}`, text(song.mimeType, 'audio/mpeg')]}
                      actions={
                        <>
                          {mediaUrl ? <audio controls preload="none" src={mediaUrl} style={{ height: 30, maxWidth: 200 }} /> : null}
                          <Button
                            variant="ghost"
                            icon={<Trash2 size={14} />}
                            aria-label="删除角色歌曲"
                            onClick={() =>
                              ctx.remove(`/api/v1/preset-songs/${encodeURIComponent(songId)}`, `确定删除歌曲「${text(song.title, songId)}」？`)
                            }
                          />
                        </>
                      }
                    />
                  );
                })}
              </div>
              {!filteredSongs.length ? (
                <EmptyState text="暂无角色真唱歌单，在右侧上传角色专属音色歌曲片段后即可秒发真唱。" />
              ) : null}
            </Panel>
          }
          aside={
            <Panel accent="rose">
              <PanelHeading title="上传角色歌曲" description="推荐副歌 20 秒片段" />
              <form className="ws-vertical-form" onSubmit={submitPresetSong}>
                <label>
                  <span>演唱角色</span>
                  <select value={songPersonaId} onChange={(e) => setSongPersonaId(e.target.value)}>
                    {people.map((persona) => (
                      <option key={itemId(persona)} value={itemId(persona)}>
                        {text(persona.name, itemId(persona))}
                      </option>
                    ))}
                    <option value="*">公共通用（*）</option>
                  </select>
                </label>
                <div className="ws-form-row-2">
                  <label>
                    <span>歌名</span>
                    <input type="text" value={songTitle} onChange={(e) => setSongTitle(e.target.value)} placeholder="如：小美满" />
                  </label>
                  <label>
                    <span>曲风</span>
                    <select value={songStyle} onChange={(e) => setSongStyle(e.target.value)}>
                      <option value="pop">流行</option>
                      <option value="sweet">甜美情歌</option>
                      <option value="lullaby">晚安哄睡</option>
                      <option value="ancient">古风国风</option>
                      <option value="dj">动感节拍</option>
                      <option value="folk">民谣清唱</option>
                      <option value="douyin">热门热歌</option>
                    </select>
                  </label>
                </div>
                <div className="ws-form-row-2">
                  <label>
                    <span>截取起点（秒）</span>
                    <input type="number" min="0" max="600" value={songStartSec} onChange={(e) => setSongStartSec(e.target.value)} />
                  </label>
                  <label>
                    <span>裁剪时长（0=不裁）</span>
                    <input type="number" min="0" max="60" value={songClipSec} onChange={(e) => setSongClipSec(e.target.value)} />
                  </label>
                </div>
                <label>
                  <span>点歌触发词（逗号分隔）</span>
                  <input type="text" value={songTriggers} onChange={(e) => setSongTriggers(e.target.value)} placeholder="可选，如：哄睡, 晚安曲" />
                </label>
                <label>
                  <span>随歌台词（留空自动生成）</span>
                  <input type="text" value={songCaption} onChange={(e) => setSongCaption(e.target.value)} placeholder="哼两句给你听~" />
                </label>
                <label className="sticker-file-picker">
                  <Music size={14} />
                  <span>{songFile ? songFile.name : '选择 MP3/WAV/M4A/OGG/FLAC'}</span>
                  <input
                    type="file"
                    accept="audio/mpeg,audio/wav,audio/mp4,audio/ogg,audio/flac,.mp3,.wav,.m4a,.ogg,.flac"
                    onChange={(e) => setSongFile(e.target.files?.[0] || null)}
                  />
                </label>
                <Button type="submit" variant="primary" icon={<Plus size={14} />} disabled={songBusy || !songFile}>
                  {songBusy ? '处理上传中…' : '上传并裁剪入库'}
                </Button>
                {songNotice ? <p className="module-inline-note">{songNotice}</p> : null}
              </form>
            </Panel>
          }
        />
      ) : null}

      {active === 'generation' ? <MediaModule data={data} ctx={ctx} embeddedSection="generation" /> : null}
      {active === 'history' ? <MediaModule data={data} ctx={ctx} embeddedSection="history" /> : null}
    </ModuleShell>
  );
}
