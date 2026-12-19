import { ArrowUpRight, CheckCircle2, Play, Volume2 } from 'lucide-react';
import { useState } from 'react';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { apiRequest, collectionItems, type JsonMap, type ModuleData } from '../../lib/api';
import { PolicyPanel } from './PolicyPanel';
import {
  asRecord,
  EmptyState,
  enabled,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  RecordTable,
  SectionTabs,
  text,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const MEDIA_TABS = new Set(['visual', 'voice']);

export function MediaModule({
  data,
  ctx,
  embeddedSection,
}: {
  data: ModuleData;
  ctx: RenderContext;
  embeddedSection?: 'voice' | 'generation' | 'history';
}) {
  const policies = Object.fromEntries(collectionItems<JsonMap>(data.integrations).map((entry) => [text(entry.id), asRecord(entry.config)]));
  const quotas = asRecord(data.mediaQuotas);
  const visualHistory = collectionItems<JsonMap>(data.visualHistory);
  const people = collectionItems<JsonMap>(data.personas);
  const voiceData = asRecord(data.voices);
  const edgeVoices = collectionItems<JsonMap>(voiceData.voices);
  const fishVoices = collectionItems<JsonMap>(voiceData.fishVoices);
  const geminiVoices = collectionItems<JsonMap>(voiceData.geminiVoices);
  const grokVoices = collectionItems<JsonMap>(voiceData.grokVoices);
  const personaVoices = asRecord(voiceData.personaVoices);
  const fishConfigured = enabled(voiceData.fishConfigured);
  const geminiConfigured = enabled(voiceData.geminiConfigured);
  const grokConfigured = enabled(voiceData.grokConfigured);

  const [voiceDrafts, setVoiceDrafts] = useState<Record<string, JsonMap>>({});
  const [savingPersonaVoice, setSavingPersonaVoice] = useState('');
  const [testingPersonaVoice, setTestingPersonaVoice] = useState('');
  const [applyingVoicePreset, setApplyingVoicePreset] = useState('');
  const [voiceNotice, setVoiceNotice] = useState('');
  const [previewAudioUrl, setPreviewAudioUrl] = useState('');

  const active = MEDIA_TABS.has(ctx.tab) ? ctx.tab : 'visual';

  const voiceEntryFor = (pid: string): JsonMap => {
    if (voiceDrafts[pid]) return voiceDrafts[pid];
    const saved = asRecord(personaVoices[pid]);
    const defaultEngine = fishVoices.length ? 'fish' : 'edge';
    const defaultVoiceId =
      defaultEngine === 'fish'
        ? fishVoices[0]
          ? text(fishVoices[0].id, '')
          : ''
        : edgeVoices[0]
          ? text(edgeVoices[0].id, 'zh-CN-XiaoyiNeural')
          : 'zh-CN-XiaoyiNeural';
    return {
      personaId: pid,
      engine: text(saved.engine, defaultEngine),
      voiceId: text(saved.voiceId, defaultVoiceId),
      rate: text(saved.rate, '+0%'),
      pitch: text(saved.pitch, '+0Hz'),
      stylePrompt: text(saved.stylePrompt, ''),
    };
  };

  const updateVoiceDraft = (pid: string, patch: JsonMap) => {
    setVoiceDrafts((prev) => ({
      ...prev,
      [pid]: { ...voiceEntryFor(pid), ...patch },
    }));
  };

  const voiceCatalogFor = (engine: string) => {
    if (engine === 'fish') return fishVoices;
    if (engine === 'gemini') return geminiVoices;
    if (engine === 'grok') return grokVoices.length ? grokVoices : edgeVoices;
    if (engine === 'auto') return fishVoices.length ? fishVoices : grokVoices.length ? grokVoices : edgeVoices;
    return edgeVoices;
  };

  const savePersonaVoice = async (pid: string) => {
    setSavingPersonaVoice(pid);
    setVoiceNotice('');
    const draft = voiceEntryFor(pid);
    try {
      await apiRequest('/api/v1/voice/voices', {
        method: 'PUT',
        body: JSON.stringify({
          personaId: pid,
          engine: text(draft.engine, 'edge'),
          voiceId: text(draft.voiceId, ''),
          rate: text(draft.rate, '+0%'),
          pitch: text(draft.pitch, '+0Hz'),
          stylePrompt: text(draft.stylePrompt, ''),
        }),
      });
      setVoiceNotice(`已保存角色「${pid}」的音色配置。`);
      ctx.reload();
    } catch (cause) {
      setVoiceNotice(cause instanceof Error ? cause.message : '保存音色配置失败');
    } finally {
      setSavingPersonaVoice('');
    }
  };

  const testPersonaVoice = async (pid: string) => {
    setTestingPersonaVoice(pid);
    setVoiceNotice('');
    setPreviewAudioUrl('');
    const draft = voiceEntryFor(pid);
    const engine = text(draft.engine, 'edge');
    try {
      const result = await apiRequest<JsonMap>('/api/v1/voice/tts', {
        method: 'POST',
        body: JSON.stringify({
          personaId: pid,
          engine,
          voice: text(draft.voiceId, ''),
          rate: text(draft.rate, '+0%'),
          pitch: text(draft.pitch, '+0Hz'),
          stylePrompt: text(draft.stylePrompt, ''),
          text: '你好呀，我是你的伙伴，今天有什么我可以陪你聊聊的吗？',
        }),
      });
      if (enabled(result.ok) && text(result.audioUrl, '')) {
        setPreviewAudioUrl(text(result.audioUrl, ''));
        setVoiceNotice(`试听生成成功：引擎 ${text(result.engine, engine)} · 音色 ${text(result.voice, '')}`);
      } else {
        setVoiceNotice(text(result.message, '当前引擎未产生云端音频，系统已提示回退浏览器本地朗读。'));
      }
    } catch (cause) {
      setVoiceNotice(cause instanceof Error ? cause.message : '试听请求失败');
    } finally {
      setTestingPersonaVoice('');
    }
  };

  const applyVoicePreset = async (presetId: 'fish' | 'gemini' | 'edge') => {
    setApplyingVoicePreset(presetId);
    setVoiceNotice('');
    const currentVoicePolicy = asRecord(policies.voice_policy);
    const presetConfig: JsonMap =
      presetId === 'fish'
        ? {
            ...currentVoicePolicy,
            ttsEnabled: true,
            ttsEngine: 'fish',
            ttsModel: 's3-pro',
            ttsApiBase: 'https://api.fish.audio',
            ttsCredentialRef: 'ERDAI_FISH_API_KEY',
            ttsLanguage: 'zh',
            ttsMaxChars: 260,
            ttsTimeoutSeconds: 60,
            ttsGroupCasualEnabled: true,
            ttsGroupCasualProbability: 0.15,
            ttsGroupCooldownSeconds: 900,
          }
        : presetId === 'gemini'
          ? {
              ...currentVoicePolicy,
              ttsEnabled: true,
              ttsEngine: 'gemini',
              ttsModel: 'gemini-3.8-flash-tts',
              ttsApiBase: 'https://generativelanguage.googleapis.com/v1beta',
              ttsCredentialRef: 'GEMINI_API_KEY_2',
              ttsLanguage: 'zh',
              ttsMaxChars: 260,
              ttsTimeoutSeconds: 60,
              ttsGroupCasualEnabled: true,
              ttsGroupCasualProbability: 0.15,
              ttsGroupCooldownSeconds: 900,
            }
          : {
              ...currentVoicePolicy,
              ttsEnabled: true,
              ttsEngine: 'edge',
              ttsLanguage: 'zh',
              ttsMaxChars: 260,
              ttsTimeoutSeconds: 45,
              ttsGroupCasualEnabled: true,
              ttsGroupCasualProbability: 0.15,
              ttsGroupCooldownSeconds: 900,
            };
    try {
      await apiRequest('/api/v1/integrations/voice_policy', {
        method: 'PUT',
        body: JSON.stringify(presetConfig),
      });
      const label = presetId === 'fish' ? 'Fish S3 真人高拟真' : presetId === 'gemini' ? 'Gemini 3.8 原生情感语音' : '免费 Edge 纯中文自然';
      setVoiceNotice(`已套用「${label}」推荐 TTS 参数并立即生效（上限 260 字，群偶发 15% / 900s 冷却）。`);
      ctx.reload();
    } catch (cause) {
      setVoiceNotice(cause instanceof Error ? cause.message : '套用语音预设失败');
    } finally {
      setApplyingVoicePreset('');
    }
  };

  const generationSection = (
    <WorkspaceSplit
      ratio="wide"
      primary={
        <div className="module-policy-grid">
          <PolicyPanel title="每日媒体额度与白名单" description="限制非管理员单日生图和生视频次数。" value={quotas} endpointPath="/api/v1/runtime/media-quotas" accent="cyan" onEdit={ctx.openEditor} />
          <PolicyPanel title="照片、自拍与安全约束" description="控制画风审计模型、非管理员自拍锁定与画质参数。" value={policies.image_policy} endpointPath="/api/v1/integrations/image_policy" accent="rose" onEdit={ctx.openEditor} />
        </div>
      }
      aside={
        <PolicyPanel
          title="媒体生成与视频参数"
          description="视频异步接管、分辨率、时长与重试参数。"
          value={policies.media_policy}
          endpointPath="/api/v1/integrations/media_policy"
          accent="cyan"
          compact
          maxFields={10}
          onEdit={ctx.openEditor}
        />
      }
    />
  );

  const historySection = (
    <Panel accent="amber">
      <PanelHeading title="近期视觉生成记录" description="追踪生图/视频的尝试次数与当前外观库版本。" />
      <RecordTable
        items={visualHistory}
        columns={[
          { key: 'createdAt', label: '时间' },
          { key: 'mediaType', label: '类型' },
          { key: 'attempt', label: '尝试次数' },
          { key: 'appearanceRevision', label: '外观版本' },
        ]}
        empty="暂无视觉生成历史记录。"
      />
    </Panel>
  );

  const voiceSection = (
    <>
      <WorkspaceSplit
        ratio="wide"
        primary={
          <Panel accent="cyan">
            <PanelHeading title="一键套用推荐 TTS 引擎方案" description="自动配置超时、字数上限与群聊 15% 偶发语音冷却策略。" />
            <div className="voice-preset-bar">
              <Button variant="primary" disabled={applyingVoicePreset !== ''} onClick={() => void applyVoicePreset('fish')}>
                {applyingVoicePreset === 'fish' ? '应用中…' : 'Fish S3-Pro 真人高拟真（首选）'}
              </Button>
              <Button variant="secondary" disabled={applyingVoicePreset !== ''} onClick={() => void applyVoicePreset('gemini')}>
                {applyingVoicePreset === 'gemini' ? '应用中…' : 'Gemini 3.8 原生情感语音'}
              </Button>
              <Button variant="secondary" disabled={applyingVoicePreset !== ''} onClick={() => void applyVoicePreset('edge')}>
                {applyingVoicePreset === 'edge' ? '应用中…' : '免费 Edge 纯中文自然'}
              </Button>
            </div>
            {voiceNotice ? (
              <p className="module-inline-note" style={{ marginTop: 10 }}>
                <Volume2 size={14} /> {voiceNotice}
              </p>
            ) : null}
            {previewAudioUrl ? (
              <div className="voice-audio-preview" style={{ marginTop: 10 }}>
                <span>试听：</span>
                <audio controls autoPlay src={previewAudioUrl} />
              </div>
            ) : null}
          </Panel>
        }
        aside={
          <PolicyPanel
            title="全局语音合成策略"
            description="默认 TTS 引擎、群聊偶发概率与最长字数。"
            value={policies.voice_policy}
            endpointPath="/api/v1/integrations/voice_policy"
            accent="cyan"
            compact
            onEdit={ctx.openEditor}
          />
        }
      />

      <Panel accent="rose">
        <PanelHeading title="全角色专属音色矩阵" description="为每位角色绑定独立的 Fish / Gemini / Edge 声线，支持即时合成试听。" />
        <div className="voice-persona-grid">
          {people.map((persona) => {
            const pid = itemId(persona);
            const draft = voiceEntryFor(pid);
            const engine = text(draft.engine, 'edge');
            const catalog = voiceCatalogFor(engine);
            const currentVoiceId = text(draft.voiceId, '');
            const hasInCatalog = catalog.some((item) => text(item.id) === currentVoiceId);
            return (
              <article className="voice-persona-card" key={pid}>
                <div className="voice-persona-head">
                  <strong>{text(persona.name, pid)}</strong>
                  <small>{pid}</small>
                </div>
                <div className="voice-persona-fields">
                  <label>
                    <span>合成引擎</span>
                    <select
                      value={engine}
                      onChange={(e) => {
                        const nextEngine = e.target.value;
                        const nextList = voiceCatalogFor(nextEngine);
                        updateVoiceDraft(pid, {
                          engine: nextEngine,
                          voiceId: nextList[0] ? text(nextList[0].id, currentVoiceId) : currentVoiceId,
                        });
                      }}
                    >
                      <option value="fish">Fish S3-Pro（首选{fishConfigured ? '' : ' · 未配Key'}）</option>
                      <option value="edge">Edge Neural（免费）</option>
                      <option value="gemini">Gemini 3.8 Native{geminiConfigured ? '' : '（未配Key）'}</option>
                      <option value="auto">智能优先 (Fish → Gemini → Grok → Edge)</option>
                      <option value="grok">Grok TTS{grokConfigured ? '' : '（未配Key）'}</option>
                      <option value="openai">独立 OpenAI TTS</option>
                      <option value="browser">浏览器本地朗读</option>
                    </select>
                  </label>
                  <label>
                    <span>音色名称</span>
                    <select value={currentVoiceId} onChange={(e) => updateVoiceDraft(pid, { voiceId: e.target.value })}>
                      {!hasInCatalog && currentVoiceId ? (
                        <option value={currentVoiceId}>
                          {currentVoiceId.length > 18 ? `${currentVoiceId.slice(0, 14)}…` : currentVoiceId}（当前值）
                        </option>
                      ) : null}
                      {catalog.map((spec) => {
                        const specId = text(spec.id);
                        const specName = text(spec.name, specId);
                        const shortId = specId.length > 16 ? `${specId.slice(0, 8)}…` : specId;
                        return (
                          <option key={specId} value={specId}>
                            {specName === specId ? shortId : `${specName} (${shortId})`}
                          </option>
                        );
                      })}
                    </select>
                  </label>
                  {engine === 'fish' ? (
                    <label style={{ gridColumn: '1 / -1' }}>
                      <span>Fish reference_id</span>
                      <input type="text" value={currentVoiceId} onChange={(e) => updateVoiceDraft(pid, { voiceId: e.target.value })} placeholder="粘贴 Fish 模型 ID" />
                    </label>
                  ) : null}
                  {engine === 'edge' ? (
                    <>
                      <label>
                        <span>语速</span>
                        <input type="text" value={text(draft.rate, '+0%')} onChange={(e) => updateVoiceDraft(pid, { rate: e.target.value })} placeholder="+0%" />
                      </label>
                      <label>
                        <span>音调</span>
                        <input type="text" value={text(draft.pitch, '+0Hz')} onChange={(e) => updateVoiceDraft(pid, { pitch: e.target.value })} placeholder="+0Hz" />
                      </label>
                    </>
                  ) : null}
                </div>
                {engine === 'gemini' ? (
                  <div className="voice-style-prompt">
                    <label>
                      <span>导演声线与气口调优（speechMetadata.style）</span>
                      <input
                        type="text"
                        value={text(draft.stylePrompt, '')}
                        onChange={(e) => updateVoiceDraft(pid, { stylePrompt: e.target.value })}
                        placeholder="例如：自然放松、带真实轻呼吸与熟人笑意的微信语音口吻"
                      />
                    </label>
                    <div className="persona-badge-row" style={{ marginTop: 6 }}>
                      {[
                        { label: '微信松弛口吻', val: '自然松弛、像熟人随手发微信语音条，保留真实轻呼吸与自然换气停顿，严禁朗读播音腔' },
                        { label: '温柔微醺耳语', val: '深夜温润低柔、语速舒缓带轻微醺呼吸感与贴耳轻语温度，温柔治愈不急促' },
                        { label: '轻柔清唱哼歌', val: '以柔和清唱与旋律轻哼感演绎，节奏放慢、韵尾自然舒展并留出换气气口' },
                        { label: '傲娇护短反差', val: '吐字清脆利落带三分嘴硬小傲娇与微挑笑意，外冷内热绝不甜腻客服腔' },
                      ].map((chip) => (
                        <Button key={chip.label} variant="ghost" onClick={() => updateVoiceDraft(pid, { stylePrompt: chip.val })}>
                          {chip.label}
                        </Button>
                      ))}
                    </div>
                  </div>
                ) : null}
                <div className="voice-persona-actions">
                  <Button variant="secondary" icon={<Play size={14} />} disabled={testingPersonaVoice === pid} onClick={() => void testPersonaVoice(pid)}>
                    {testingPersonaVoice === pid ? '合成中…' : '试听效果'}
                  </Button>
                  <Button variant="primary" icon={<CheckCircle2 size={14} />} disabled={savingPersonaVoice === pid} onClick={() => void savePersonaVoice(pid)}>
                    {savingPersonaVoice === pid ? '保存中…' : '保存音色'}
                  </Button>
                </div>
              </article>
            );
          })}
          {!people.length ? <EmptyState text="暂无角色卡可供配置音色。" /> : null}
        </div>
      </Panel>
    </>
  );

  if (embeddedSection === 'voice') return voiceSection;
  if (embeddedSection === 'generation') return generationSection;
  if (embeddedSection === 'history') return historySection;

  return (
    <ModuleShell accent="rose">
      <WorkspaceHeader
        title="语音、生图与额度"
        subtitle="统筹每日图片/视频生成额度、出图安全策略与全角色 TTS 语音引擎试听；参考图与存货素材请前往独立专页。"
        actions={
          <>
            <Button variant="ghost" icon={<ArrowUpRight size={14} />} onClick={() => ctx.onNavigate('roles', 'appearance')}>
              角色外观
            </Button>
            <Button variant="ghost" icon={<ArrowUpRight size={14} />} onClick={() => ctx.onNavigate('assets', 'presets')}>
              预置素材与歌单
            </Button>
          </>
        }
      />

      <MetricRail
        items={[
          { label: '每日生图额度', value: `${number(quotas.imageDailyLimit)} 张 / 天`, note: `视频 ${number(quotas.videoDailyLimit)} 条 / 天` },
          {
            label: '非管理员限制',
            value: enabled(policies.image_policy?.nonAdminPersonaOnly) ? '仅角色自拍' : '不限题材',
            note: '防滥用生图额度',
          },
          {
            label: '语音通道',
            value: `Fish ${fishConfigured ? '就绪' : '未配'} · Gemini ${geminiConfigured ? '就绪' : '未配'}`,
            tone: fishConfigured || geminiConfigured ? 'ok' : 'warn',
            note: '支持热切首选引擎',
          },
          { label: '近期视觉记录', value: number(visualHistory.length), note: '最近 40 次生图/生视频' },
        ]}
      />

      <SectionTabs
        label="语音与生成策略"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'visual', label: '生图、视频与每日额度', count: visualHistory.length },
          { id: 'voice', label: '语音策略与角色音色', count: people.length },
        ]}
      />

      {active === 'visual' ? (
        <>
          {generationSection}
          {historySection}
        </>
      ) : null}

      {active === 'voice' ? voiceSection : null}
    </ModuleShell>
  );
}
