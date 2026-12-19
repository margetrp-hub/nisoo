# Nisoo internal release builder. Never place its output inside the source tree.
import argparse
import csv
import hashlib
import json
import os
from pathlib import Path

# Explicit identity decisions. Never derive foreign keys from display names or Drive aliases.
PREVIEW = {'kmei': 'K妹', 'cmei': 'C妹', 'gmei': 'G妹', 'dafeiyu': '大肥鱼', 'hajimi': '哈吉米'}
HOLD = {'doubao': '旧 Gem 同 ID 指小助理', 'xiaoman': '小满和小助理身份待核',
        'luna-lab': '红后与露娜身份待核', 'xia-tingwan': '实验角色'}
SLOTS = ('idle', 'talking', 'listening', 'thinking', 'working', 'happy', 'startup')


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
    voices = [dict(personaId=pid, engine='edge', voiceId=voice['edgeVoice'],
                   rate=voice.get('edgeRate', '+0%'), pitch=voice.get('edgePitch', '+0Hz'),
                   stylePrompt=voice.get('geminiStyleHint', ''))] if voice.get('edgeVoice') else []
    profile = card.get('runtimeProfile', {})
    runtime = {key: profile[key] for key in ('maxReplyChars', 'maxReplySentences', 'expressionPrompt',
               'visualPromptOverride', 'catchphrases') if key in profile}
    return dict(voices=voices, runtimeProfiles=[dict(personaId=pid, **runtime)] if runtime else [], format='nisoo-pack', formatVersion=1, contentLicense='internal-preview',
                personas=[persona], samples=samples, traits=traits)


def build(packs, avatars, drive, output):
    if output.resolve().is_relative_to(Path(__file__).resolve().parents[1]):
        raise ValueError('Use a private data directory outside the repository')
    with drive.open(encoding='utf-8-sig') as f:
        rows = list(csv.DictReader(f))
    index = {}
    inventory = [{'id': 'aqi', 'source': 'builtin', 'status': 'builtin'}]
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
        # Only include matched avatar clips. Never import Gem, chats or private runtime settings.
        expected = {(r['本机匹配（训练库与旧头像）'], r['MD5']) for r in rows
                    if r['类别'] == '动态头像' and r['路径角色线索（未认定）'] == pid}
        media = {slot: (avatars / pid / 'states' / (slot + '.mp4')).read_bytes() for slot in SLOTS}
        actual = {(f'旧头像/{pid}/states/{slot}.mp4', hashlib.md5(data).hexdigest())
                  for slot, data in media.items() if 0 < len(data) <= 64 << 20}
        if len(actual) != len(SLOTS) or actual != expected:
            raise ValueError(f'Unverified avatar set: {pid}')
        manifest = encode(dict(schema=1, pack=pack, states={k: hashlib.sha256(v).hexdigest() for k, v in media.items()}))
        revision = hashlib.sha256(manifest).hexdigest()
        folder = output / revision
        folder.mkdir(parents=True, exist_ok=True)
        for name, data in [('release.json', manifest)] + [(k+'.mp4', v) for k, v in media.items()]:
            target = folder / name
            if target.exists():
                if target.read_bytes() != data:
                    raise ValueError(f'Damaged release: {target}')
            else:
                with target.open('xb') as f:
                    f.write(data)
        index[pid] = revision
        entry.update(revision=revision, states=len(media))
    if set(index) != set(PREVIEW):
        raise ValueError('Incomplete release, previous catalog unchanged')
    for name, data in [('inventory', inventory), ('catalog', index)]:
        temp = output / f'.{name}-{os.getpid()}.tmp'
        temp.write_bytes(encode(data))
        temp.replace(output / (name+'.json'))
    print(f'{len(inventory)} identities, {len(index)} internal packs, {len(index)*len(SLOTS)} verified clips')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    for arg in ('packs', 'avatars', 'drive', 'output'):
        parser.add_argument('--'+arg, type=Path, required=True)
    build(**vars(parser.parse_args()))
