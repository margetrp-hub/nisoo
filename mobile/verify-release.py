"""Verify compiled APK data, never substitute source settings for a release build."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import xml.etree.ElementTree as ET
from zipfile import ZipFile

ANDROID = '{http://schemas.android.com/apk/res/android}'


def check(manifest, network, config, resource_refs=('@xml/nisoo_network_security',)):
    app = manifest.find('application')
    if app is None or app.get(ANDROID + 'usesCleartextTraffic') != 'false':
        raise ValueError('Release must disable cleartext traffic')
    if app.get(ANDROID + 'debuggable', 'false') != 'false':
        raise ValueError('Debug build cannot satisfy Release policy')
    if app.get(ANDROID + 'networkSecurityConfig') not in resource_refs:
        raise ValueError('Unexpected network security resource')
    if (network.tag != 'network-security-config' or len(network) != 1 or
            network[0].tag != 'base-config' or len(network[0]) or
            network[0].get('cleartextTrafficPermitted') != 'false'):
        raise ValueError('Network configuration must deny cleartext without exceptions')
    if (config.get('server') != {'androidScheme': 'https', 'cleartext': False, 'allowNavigation': []}
            or config['server']['cleartext'] is not False
            or config['android'].get('allowMixedContent') is not False):
        raise ValueError('Unexpected WebView navigation or mixed-content settings')


def check_generated():
    root = Path(__file__).resolve().parent / 'android/app/src'
    manifest = ET.parse(root / 'release/AndroidManifest.xml').getroot()
    network = ET.parse(root / 'release/res/xml/nisoo_network_security.xml').getroot()
    config = json.loads((root / 'main/assets/capacitor.config.json').read_text(encoding='utf-8'))
    check(manifest, network, config)
    print('Generated Android policy validated. APK still required.')


def _find_latest_aapt2(sdk: Path) -> str:
    exe = 'aapt2.exe' if os.name == 'nt' else 'aapt2'
    bt_root = sdk / 'build-tools'
    if bt_root.is_dir():
        candidates = sorted(
            (p / exe for p in bt_root.iterdir() if p.is_dir() and (p / exe).is_file()),
            key=lambda p: [int(x) if x.isdigit() else x for x in re.split(r'(\d+)', p.parent.name)],
        )
        if candidates:
            return str(candidates[-1])
    return str(bt_root / '34.0.0' / exe)


def main(apk):
    sdk = Path(os.getenv('ANDROID_HOME') or os.environ['ANDROID_SDK_ROOT'])
    tool = shutil.which('apkanalyzer') or str(sdk / 'cmdline-tools/latest/bin' / (
        'apkanalyzer.bat' if os.name == 'nt' else 'apkanalyzer'))
    aapt = shutil.which('aapt2') or _find_latest_aapt2(sdk)

    def xml(*args):
        return ET.fromstring(subprocess.check_output([tool, *args, str(apk)]))

    manifest = xml('manifest', 'print')
    # AAPT2 shortens paths in release builds. Resolve the actual ID and file together.
    resources = subprocess.check_output([aapt, 'dump', 'resources', str(apk)]).decode('utf-8', errors='replace')
    matches = re.findall(r'(?m)^\s*resource (0x[\da-fA-F]+) xml/nisoo_network_security[ \t]*\r?\n'
                         r'\s*\(\) \(file\) (res/\S+\.xml) type=XML\s*$', resources)
    if len(matches) != 1:
        raise ValueError('Missing or ambiguous release network policy')
    resource_id, path = matches[0]
    network = xml('resources', 'xml', '--file', path)
    with ZipFile(apk) as archive:
        config = json.loads(archive.read('assets/capacitor.config.json'))
    check(manifest, network, config, ('@xml/nisoo_network_security', '@ref/' + resource_id))
    badging = subprocess.check_output([aapt, 'dump', 'badging', str(apk)]).decode('utf-8', errors='replace')
    if (config.get('appName') != 'Nisoo' or "application-label:'Nisoo'" not in badging or
            not re.search(r"(?m)^launchable-activity: .*label='Nisoo'", badging)):
        raise ValueError('Packaged application and launcher must be named Nisoo')
    version = (Path(__file__).resolve().parents[1] / 'VERSION').read_text().strip()
    major, minor, patch = map(int, version.split('.'))
    if (manifest.get(ANDROID + 'versionName') != version or
            manifest.get(ANDROID + 'versionCode') != str(major * 10000 + minor * 100 + patch)):
        raise ValueError('Release version differs from VERSION')
    print('versionName', version, 'versionCode', manifest.attrib[ANDROID + 'versionCode'], 'SHA256', hashlib.sha256(apk.read_bytes()).hexdigest())


if __name__ == '__main__':
    if sys.argv[1:] == ['--generated']:
        check_generated()
    else:
        main(Path(sys.argv[1]))
