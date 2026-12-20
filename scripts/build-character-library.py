# Nisoo internal release builder. Never place its output inside the source tree.
import argparse
import csv
import hashlib
import json
import os
from pathlib import Path

# Explicit identity decisions. Never derive foreign keys from display names or Drive aliases.
PREVIEW = {
    'kmei': 'K妹',
    'cmei': 'C妹',
    'gmei': 'G妹',
    'dafeiyu': '大肥鱼',
    'hajimi': '哈吉米',
    'doubao': 'SEED豆包',
    'glm': 'G小谱',
    'qwen': '千问大小姐',
    'grok': 'X妹',
}
HOLD = {
    'xiaoman': '小满和小助理身份待核',
    'luna-lab': '红后与露娜身份待核',
    'xia-tingwan': '实验角色',
}
SLOTS = ('idle', 'talking', 'listening', 'thinking', 'working', 'happy', 'startup')
STATIC_IDLE_EXTS = ('.webp', '.png', '.jpg')
EDGE_VOICE_BY_PERSONA = {
    'doubao': 'zh-CN-XiaoyiNeural',
    'dafeiyu': 'zh-CN-XiaoxiaoNeural',
    'hajimi': 'zh-TW-HsiaoChenNeural',
    'cmei': 'zh-TW-HsiaoYuNeural',
    'gmei': 'zh-CN-XiaoxiaoNeural',
    'kmei': 'zh-CN-XiaoyiNeural',
    'glm': 'zh-CN-XiaoyiNeural',
    'qwen': 'zh-CN-XiaoxiaoNeural',
    'grok': 'zh-TW-HsiaoYuNeural',
    'xiaoman': 'zh-CN-XiaoxiaoNeural',
    'luna-lab': 'zh-TW-HsiaoYuNeural',
}
GROK_TO_EDGE_VOICE = {
    'una': 'zh-TW-HsiaoYuNeural',
    'eve': 'zh-CN-XiaoyiNeural',
    'ara': 'zh-CN-XiaoxiaoNeural',
    'rex': 'zh-CN-YunxiNeural',
    'sal': 'zh-CN-XiaoxiaoNeural',
    'leo': 'zh-CN-YunyangNeural',
}


def resolve_edge_voice(pid, raw_voice):
    cleaned = (raw_voice or '').strip()
    if '-' in cleaned and cleaned.endswith('Neural'):
        return cleaned
    if pid in EDGE_VOICE_BY_PERSONA:
        return EDGE_VOICE_BY_PERSONA[pid]
    return GROK_TO_EDGE_VOICE.get(cleaned.lower(), 'zh-CN-XiaoxiaoNeural')


def is_valid_static_image(ext, data):
    if ext == '.webp':
        return len(data) >= 12 and data[:4] == b'RIFF' and data[8:12] == b'WEBP'
    if ext == '.png':
        return len(data) >= 8 and data[:8] == b'\x89PNG\r\n\x1a\n'
    if ext == '.jpg':
        return len(data) >= 3 and data[:3] == b'\xff\xd8\xff'
    return False


def encode(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, indent=2).encode()


def normalize(card):
    pid = card['personaId']
    fields = ('name', 'description', 'personality', 'scenario', 'firstMessage', 'systemPrompt',
              'postHistoryInstructions', 'messageExample', 'tags', 'visualDescription')
    persona = {key: card[key] for key in fields if key in card}
    persona.update(id=pid, namespace='default', sourceFormat='nisoo-studio', characterVersion='1.0.0')
    samples = [dict(personaId=pid, sceneTags=s.get('tags', []), relationshipStage=s.get('stage', ''),
                    emotion=s.get('emotion', ''), context=s['context'], candidateReplies=s['replies'],
                    forbiddenExpressions=s.get('forbidden', []), weight=s.get('weight', 1), enabled=True)
               for s in card['samples']]
    traits = [dict(personaId=pid, name=t['name'], description=t['description'], triggers=t.get('triggers', []),
                   weight=t.get('weight', 1), enabled=True) for t in card['traits']]
    for kind, rows in [('samples', samples), ('traits', traits)]:
        for index, row in enumerate(rows):
            row.update(id=f'studio-{pid}-{kind}-{index}', source='nisoo-studio')
    voice = card.get('voiceProfile', {})
    raw_edge = (voice.get('edgeVoice') or '').strip()
    voices = [dict(personaId=pid, engine='edge', voiceId=resolve_edge_voice(pid, raw_edge),
                   rate=voice.get('edgeRate', '+0%'), pitch=voice.get('edgePitch', '+0Hz'),
                   stylePrompt=voice.get('geminiStyleHint', ''))] if raw_edge else []
    profile = card.get('runtimeProfile', {})
    runtime = {key: profile[key] for key in ('maxReplyChars', 'maxReplySentences', 'expressionPrompt',
               'visualPromptOverride', 'catchphrases') if key in profile}
    return dict(voices=voices, runtimeProfiles=[dict(personaId=pid, **runtime)] if runtime else [], format='nisoo-pack', formatVersion=1, contentLicense='internal-preview',
                personas=[persona], samples=samples, traits=traits)


def load_avatar_media(pid, avatars, rows):
    states_dir = avatars / pid / 'states'
    mp4_paths = {slot: states_dir / f'{slot}.mp4' for slot in SLOTS}
    if all(p.is_file() for p in mp4_paths.values()):
        expected = {(r['本机匹配（训练库与旧头像）'], r['MD5']) for r in rows
                    if r['类别'] == '动态头像' and r['路径角色线索（未认定）'] == pid}
        media = {slot: path.read_bytes() for slot, path in mp4_paths.items()}
        actual = {(f'旧头像/{pid}/states/{slot}.mp4', hashlib.md5(data).hexdigest())
                  for slot, data in media.items() if 0 < len(data) <= 64 << 20}
        if len(actual) != len(SLOTS) or (expected and actual != expected):
            raise ValueError(f'Unverified avatar set: {pid}')
        return [(slot, f'{slot}.mp4', data) for slot, data in media.items()]
    for ext in STATIC_IDLE_EXTS:
        candidate = states_dir / f'idle{ext}'
        if candidate.is_file():
            data = candidate.read_bytes()
            if 0 < len(data) <= 64 << 20 and is_valid_static_image(ext, data):
                return [('idle', f'idle{ext}', data)]
    raise ValueError(f'Unverified avatar set (missing 7 mp4 clips or static idle portrait): {pid}')


def build(packs, avatars, drive, output):
    if output.resolve().is_relative_to(Path(__file__).resolve().parents[1]):
        raise ValueError('Use a private data directory outside the repository')
    with drive.open(encoding='utf-8-sig') as f:
        rows = list(csv.DictReader(f))
    index = {}
    inventory = [{'id': 'aqi', 'source': 'builtin', 'status': 'builtin'}]
    total_assets = 0
    for file in sorted(packs.glob('*.json')):
        raw = file.read_bytes()
        card = json.loads(raw)
        pid = card['personaId']
        if pid != file.stem or pid not in PREVIEW | HOLD:
            raise ValueError(f'Unmapped identity: {file.name}')
        pack = normalize(card)
        entry = dict(id=pid, source='foundry', sourceSHA256=hashlib.sha256(raw).hexdigest(),
                     samples=len(pack['samples']), traits=len(pack['traits']),
                     status='hold' if pid in HOLD else 'internal', reason=HOLD.get(pid, ''),
                     driveCandidates=sum(r['路径角色线索（未认定）'] == pid for r in rows),
                     voiceSource='foundry' if card.get('voiceProfile') else 'runtime')
        inventory.append(entry)
        if pid in HOLD:
            continue
        if card['name'] != PREVIEW[pid]:
            raise ValueError(f'Name conflict: {pid}')
        # Only include matched avatar clips or verified static portrait. Never import Gem, chats or private runtime settings.
        media_items = load_avatar_media(pid, avatars, rows)
        manifest = encode(dict(schema=1, pack=pack, states={slot: hashlib.sha256(data).hexdigest() for slot, _, data in media_items}))
        revision = hashlib.sha256(manifest).hexdigest()
        folder = output / revision
        folder.mkdir(parents=True, exist_ok=True)
        for name, data in [('release.json', manifest)] + [(fname, data) for _, fname, data in media_items]:
            target = folder / name
            if target.exists():
                if target.read_bytes() != data:
                    raise ValueError(f'Damaged release: {target}')
            else:
                with target.open('xb') as f:
                    f.write(data)
        index[pid] = revision
        total_assets += len(media_items)
        entry.update(revision=revision, states=len(media_items))
    if set(index) != set(PREVIEW):
        raise ValueError('Incomplete release, previous catalog unchanged')
    for name, data in [('inventory', inventory), ('catalog', index)]:
        temp = output / f'.{name}-{os.getpid()}.tmp'
        temp.write_bytes(encode(data))
        temp.replace(output / (name+'.json'))
    print(f'{len(inventory)} identities, {len(index)} internal packs, {total_assets} verified media assets')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    for arg in ('packs', 'avatars', 'drive', 'output'):
        parser.add_argument('--'+arg, type=Path, required=True)
    build(**vars(parser.parse_args()))
