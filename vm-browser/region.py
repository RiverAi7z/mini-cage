# Runs inside the VM. Makes the browser match the proxy's exit region.
#   region.py detect                    -> "US America/Los_Angeles en-US"
#   region.py prefs PROFILE_DIR LOCALE
import json, os, sys, time, urllib.request

LOCALES = {
    'US': 'en-US', 'GB': 'en-GB', 'CA': 'en-CA', 'AU': 'en-AU', 'NZ': 'en-NZ', 'IE': 'en-IE',
    'SG': 'en-SG', 'IN': 'en-IN', 'PH': 'en-PH', 'ZA': 'en-ZA', 'NG': 'en-NG', 'AE': 'en-AE',
    'JP': 'ja-JP', 'KR': 'ko-KR', 'TW': 'zh-TW', 'HK': 'zh-HK', 'MO': 'zh-HK', 'CN': 'zh-CN',
    'DE': 'de-DE', 'AT': 'de-AT', 'CH': 'de-CH', 'FR': 'fr-FR', 'BE': 'nl-BE', 'NL': 'nl-NL',
    'ES': 'es-ES', 'MX': 'es-MX', 'AR': 'es-AR', 'CL': 'es-CL', 'CO': 'es-CO', 'PE': 'es-PE',
    'BR': 'pt-BR', 'PT': 'pt-PT', 'IT': 'it-IT', 'PL': 'pl-PL', 'CZ': 'cs-CZ', 'RO': 'ro-RO',
    'HU': 'hu-HU', 'GR': 'el-GR', 'SE': 'sv-SE', 'NO': 'nb-NO', 'DK': 'da-DK', 'FI': 'fi-FI',
    'TR': 'tr-TR', 'UA': 'uk-UA', 'RU': 'ru-RU', 'IL': 'he-IL', 'SA': 'ar-SA',
    'TH': 'th-TH', 'VN': 'vi-VN', 'ID': 'id-ID', 'MY': 'ms-MY',
}


def detect():
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({'https': 'http://127.0.0.1:3128'}))

    def get(url):
        request = urllib.request.Request(url, headers={'User-Agent': 'curl/8'})
        return opener.open(request, timeout=10).read().decode()

    for _ in range(4):
        try:
            # Asked of claude.ai itself: a rule-based proxy may route other sites elsewhere.
            trace = dict(line.split('=', 1) for line in get('https://claude.ai/cdn-cgi/trace').splitlines() if '=' in line)
            zone = json.loads(get('https://ipinfo.io/%s/json' % trace['ip']))['timezone']
            print(trace['loc'], zone, LOCALES.get(trace['loc'], 'en-US'))
            return
        except Exception as error:
            print('region lookup failed:', error, file=sys.stderr)
            time.sleep(3)


def prefs(profile, locale):
    path = os.path.join(profile, 'Default', 'Preferences')
    os.makedirs(os.path.dirname(path), exist_ok=True)
    try:
        with open(path) as f:
            data = json.load(f)
    except (OSError, ValueError):
        data = {}
    base = locale.split('-')[0]
    languages = ','.join([locale, base] + ([] if base == 'en' else ['en-US', 'en']))
    data.setdefault('intl', {}).update(accept_languages=languages, selected_languages=languages)
    # System title bar (openbox draws none) = no window buttons; no browser sign-in prompt.
    data.setdefault('browser', {})['custom_chrome_frame'] = False
    data.setdefault('signin', {}).update(allowed=False, allowed_on_next_startup=False)
    with open(path, 'w') as f:
        json.dump(data, f)


if sys.argv[1] == 'detect':
    detect()
else:
    prefs(sys.argv[2], sys.argv[3])
