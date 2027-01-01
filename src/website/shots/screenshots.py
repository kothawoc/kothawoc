#!/usr/bin/env python3
"""Takes the pictures for the website: made-up people on hidden screens.

screenshots.sh runs it, in a network of its own, so nothing here can reach
yours. Needs Xvfb, ImageMagick and Inkscape."""
import ctypes, datetime, imaplib, json, os, shutil, socket, subprocess, sys, time
from email.message import EmailMessage

APP, WORK, OUT = sys.argv[1:4]
LANG = sys.argv[4] if len(sys.argv) > 4 else 'en'
HERE = os.path.dirname(os.path.abspath(__file__))
SCALE, WIDTH, HEIGHT = 2, 480, 720
SHOWN = 'laptop'
FIRST = 460 + 10 * ['en', 'de', 'es', 'fr', 'it', 'nl', 'ru', 'zh', 'ar'].index(LANG)  # of the screens
_words = json.load(open(HERE + '/words.json'))
def T(s): return s if LANG == 'en' else _words[s][LANG]
WHO = ['laptop', 'phone', 'server', 'ben', 'carla']
X = ctypes.CDLL('libX11.so.6'); XT = ctypes.CDLL('libXtst.so.6')
X.XOpenDisplay.restype = ctypes.c_void_p; X.XStringToKeysym.restype = ctypes.c_ulong
procs, screens, failed = [], {}, False


def start(d, *args):
    n = FIRST + WHO.index(d); home = f'{WORK}/home-{d}'
    os.makedirs(home + '/run', mode=0o700)
    procs.append(subprocess.Popen(['Xvfb', f':{n}', '-screen', '0', f'{WIDTH*SCALE}x{HEIGHT*SCALE}x24', '-nolisten', 'tcp'], stderr=subprocess.DEVNULL))
    for _ in range(50):
        if os.path.exists(f'/tmp/.X11-unix/X{n}'): break
        time.sleep(.1)
    time.sleep(.3); screens[d] = ctypes.c_void_p(X.XOpenDisplay(f':{n}'.encode()))
    env = dict(PATH='/usr/bin:/bin', HOME=home, XDG_RUNTIME_DIR=home + '/run', DISPLAY=f':{n}', QT_QPA_PLATFORM='xcb', LANGUAGE=LANG, LC_ALL=dict(en='en_GB', ar='ar_EG', zh='zh_CN').get(LANG, f'{LANG}_{LANG.upper()}') + '.UTF-8',
               QT_SCALE_FACTOR=str(SCALE), QT_QUICK_BACKEND='software', DBUS_SESSION_BUS_ADDRESS='unix:path=/nonexistent', LD_LIBRARY_PATH=os.environ.get('LD_LIBRARY_PATH', ''))
    procs.append(subprocess.Popen([APP, '--profile', f'{WORK}/{d}', '--no-tor', *args], env=env, stderr=open(f'{WORK}/{d}.err', 'w')))


def ask(d, do, **more):
    with socket.socket(socket.AF_UNIX) as s:
        s.connect(f'{WORK}/{d}/control'); s.sendall(json.dumps(dict(more, do=do)).encode() + b'\n'); b = b''
        while not b.endswith(b'\n'):
            part = s.recv(1 << 16)
            if not part: raise OSError('closed')
            b += part
    r = json.loads(b)
    if r.get('error'): raise RuntimeError(f"{d} {do}: {r['error']}")
    return r.get('result')


def state(d): return ask(d, 'state')


def known(d): return (state(d).get('groups') or []) + (ask(d, 'group.browse') or [])


def until(f, what, t=25):
    global failed
    end = time.time() + t
    while time.time() < end:
        try:
            r = f()
            if r: return r
        except OSError: pass
        time.sleep(.1)
    failed = True; print('FAIL', what, flush=True)


def click(x, y, wait=.7, d=SHOWN):
    s = screens[d]
    XT.XTestFakeMotionEvent(s, -1, int(x * SCALE), int(y * SCALE), 0)
    XT.XTestFakeButtonEvent(s, 1, 1, 0); X.XFlush(s); time.sleep(.08); XT.XTestFakeButtonEvent(s, 1, 0, 0)
    X.XFlush(s); time.sleep(wait)


def wheel(n, d=SHOWN):
    s = screens[d]; XT.XTestFakeMotionEvent(s, -1, WIDTH * SCALE // 2, HEIGHT * SCALE // 2, 0)
    for _ in range(abs(n)):
        for down in (1, 0): XT.XTestFakeButtonEvent(s, 5 if n > 0 else 4, down, 0)
        X.XFlush(s); time.sleep(.03)
    time.sleep(.6)


def shot(name, d=SHOWN):
    XT.XTestFakeMotionEvent(screens[d], -1, WIDTH * SCALE - 1, HEIGHT * SCALE - 1, 0); X.XFlush(screens[d]); time.sleep(.3)
    subprocess.run(['import', '-display', f':{FIRST + WHO.index(d)}', '-window', 'root', '-quality', '88', f'{OUT}/{name}.webp'], check=True); print('   ', name, flush=True)


def pair(a, b, **kind):
    ask(a, 'pair.show', **kind); ask(b, 'pair.read', code=state(a)['pair']['code'], **kind)
    phase = lambda d: state(d)['pair']['phase']
    if kind:
        until(lambda: phase(a) == phase(b) == 'ask', 'asked'); [ask(d, 'pair.answer', yes=True) for d in (a, b)]
        until(lambda: phase(a) == phase(b) == 'done', 'friends')
    else: until(lambda: phase(a) == phase(b) == 'done', 'paired')
    ask(a, 'pair.cancel'); ask(b, 'pair.cancel')


def event(title, day, hour, hours):
    t = datetime.datetime.now().replace(hour=hour, minute=0, second=0) + datetime.timedelta(days=day); f = '%Y%m%dT%H%M%S'
    return f'BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//made up//EN\r\nBEGIN:VEVENT\r\nUID:{title}\r\nDTSTAMP:{t:{f}}Z\r\nDTSTART:{t:{f}}\r\nDTEND:{t + datetime.timedelta(hours=hours):{f}}\r\nSUMMARY:{title}\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n'


try:
    for d in WHO: start(d, *([] if d == SHOWN else ['--no-apps']))
    until(lambda: all(state(d)['pair']['phase'] == '' for d in WHO), 'all running')
    for d, n in (('laptop', 'Laptop'), ('phone', 'Phone'), ('server', 'Old laptop'), ('ben', 'Ben’s laptop'), ('carla', 'Carla’s desktop')): ask(d, 'rename', name=T(n))
    pair('laptop', 'phone'); pair('laptop', 'server')
    ask('laptop', 'me.create', name='Anna Winter'); ask('ben', 'me.create', name='Ben Okafor'); ask('carla', 'me.create', name='Carla Rossi'); time.sleep(1)
    pair('laptop', 'ben', kind='friend'); pair('laptop', 'carla', kind='friend')
    until(lambda: sum(p['linked'] for p in state('laptop')['people']) == 2, 'both friends')
    friends = {p['name']: p['id'] for p in state('laptop')['people']}; ben, carla = friends['Ben Okafor'], friends['Carla Rossi']
    anna = {d: state(d)['people'][0]['id'] for d in ('ben', 'carla')}

    subprocess.run(['inkscape', HERE + '/lake.svg', '--export-type=png', '-w', '1600', '-o', WORK + '/lake.png'], check=True, capture_output=True, env=dict(os.environ, HOME=WORK))
    subprocess.run(['convert', WORK + '/lake.png', '-quality', '88', WORK + '/lake.jpg'], check=True)
    g = ask('laptop', 'group.create', name=T('Sailing club'), kind='public', text=T('Trips, boats and the weather'), posting='everyone')['id']
    h = ask('laptop', 'group.create', name=T('Family'), kind='private', text=T('Only for us'), posting='everyone', list=[ben])['id']
    for d in ('ben', 'carla'): until(lambda: any(x['id'] == g for x in known(d)), 'group at ' + d); ask(d, 'group.subscribe', id=g, yes=True)
    until(lambda: any(x['id'] == h for x in known('ben')), 'family group'); ask('ben', 'group.subscribe', id=h, yes=True)
    ask('carla', 'group.post', id=g, name=T('Who is coming on Saturday?'), text=T('Wind from the **south-west**, about 12 knots. We need:\n\n- [x] the big sail\n- [ ] sandwiches\n- [ ] somebody who can steer'))
    until(lambda: len(ask('laptop', 'feed')) == 1, 'first post'); k = ask('laptop', 'feed')[0]['key']
    ask('laptop', 'group.post', id=g, key=k, text=T('I am in, and bring the sandwiches.'))
    until(lambda: ask('ben', 'feed') and ask('ben', 'feed')[0]['answers'] == 1, 'reply at Ben'); ask('ben', 'group.post', id=g, key=k, text=T('Then I steer. *Ten o’clock* at the jetty?'))
    time.sleep(1.5)
    ask('ben', 'group.post', id=g, name=T('The lake this morning'), text=T('Not a cloud until noon.'), files=[WORK + '/lake.jpg'])
    until(lambda: len(ask('laptop', 'feed')) == 2 and sum(p['answers'] for p in ask('laptop', 'feed')) == 2, 'posts')
    for d, to, t in (('ben', anna['ben'], 'Did you find the charts?'), ('laptop', ben, 'Yes, they were in the boat all the time.'), ('ben', anna['ben'], 'Of course they were. **Thank you!**'), ('laptop', ben, 'See you on Saturday. I will bring the kettle.')):
        ask(d, 'talk.say', id=to, text=T(t)); time.sleep(.8)

    cals = f'{WORK}/laptop/self/calendars'; folder = {'personal': 'personal'}; os.makedirs(cals, exist_ok=True)
    for n, c in (('Family', '#1e7d52'), ('Work', '#3b6fb6'), ('Birthdays', '#c77700')):
        had = set(os.listdir(cals)); ask('laptop', 'collection.add', kind='calendars', name=T(n), color=c); (folder[n.lower()],) = set(os.listdir(cals)) - had - {'personal'}
    ask('laptop', 'collection.add', kind='contacts', name=T('Sailing club'))
    for where, name, day, hour, hours in (('family', 'Dinner at Carla’s', 2, 19, 3), ('family', 'School play', 5, 17, 2), ('work', 'Planning', 3, 10, 1), ('work', 'Call with the harbour', 4, 14, 1), ('birthdays', 'Ben', 9, 0, 24), ('personal', 'Dentist', 6, 9, 1)):
        with open(f'{cals}/{folder[where]}/{day}.ics', 'w', newline='') as f: f.write(event(name, day, hour, hours))
    ask('phone', 'control.allow', id=state('laptop')['id'], yes=True)
    p = ask('laptop', 'programs')
    with imaplib.IMAP4('127.0.0.1', 5143) as m:
        m.login(p['mailUser'], p['password'])
        for i, (who, what, text) in enumerate((('Library <desk@library.example>', 'Your books are due on Friday', 'Two books are due.'), ('Carla Rossi <carla@rossi.example>', 'Photos from the regatta', 'All of them are in the album.'), ('Harbour office <office@harbour.example>', 'Your berth for the summer', 'Berth 14 is yours again.'))):
            e = EmailMessage(); e['From'], e['To'], e['Subject'], e['Message-ID'] = who, 'anna@winter.example', what, f'<{i}@made.example>'
            e['Date'] = datetime.datetime.now().astimezone() - datetime.timedelta(hours=7 * (2 - i) + 1); e.set_content(text); m.append('INBOX', None, None, e.as_bytes())
    time.sleep(3)
    exec(open(HERE + '/pages.py').read())
finally:
    for p in reversed(procs):
        if p.poll() is None: p.terminate(); p.wait(15)
sys.exit(failed)
