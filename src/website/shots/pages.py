# The pages to take, run by screenshots.py. Places are those of the English window.
# Others have them elsewhere: wider or higher, and Arabic the other way round.

def look(d=SHOWN):
    """The window as grey pixels, by row, in its own size."""
    b = subprocess.run(['import', '-display', f':{FIRST + WHO.index(d)}', '-window', 'root', '-colorspace', 'Gray', '-depth', '8', 'gray:-'], check=True, capture_output=True).stdout
    w = WIDTH * SCALE
    return [b[i:i + w] for i in range(0, len(b), w)]


def tabs():
    """The middle of each tab, in their order, found by the lines between them."""
    rows = look()[-(16 * SCALE):-(3 * SCALE)]
    line = [x for x in range(4, WIDTH * SCALE - 4) if all(r[x] < min(r[x - 3], r[x + 3]) - 10 for r in rows)]
    edges = [0] + [x for i, x in enumerate(line) if not i or x - line[i - 1] > 4] + [WIDTH * SCALE]
    mid = [(a + b) / 2 / SCALE for a, b in zip(edges, edges[1:])]
    if len(mid) != 5: raise RuntimeError(f'{LANG}: {len(mid)} tabs')
    return mid[::-1] if LANG == 'ar' else mid


def last(y):
    """The last button of a row, from the left."""
    row = look()[int(y * SCALE)]
    if LANG == 'ar': row = row[::-1]
    card = 24 * SCALE  # its edge, and what is outside
    return max(x for x in range(card, WIDTH * SCALE - card) if abs(row[x] - row[-card]) > 3) / SCALE - 12


def go(x, y, wait): click(WIDTH - x if LANG == 'ar' else x, y, wait)
def back(): go(14, 17, .8)
def tab(x): click(x, HEIGHT - 10, 1)


# How far down things are: the menu of the first device, its buttons, from one device to the
# next, the code, the first friend, calendars, colours, and from one of these to the next.
MENU, BUTTONS, NEXT, CODE, TALK, CALENDARS, COLOURS, COLOUR = dict(zh=(81, 119, 99, 275, 154, 369, 221, 27)).get(LANG, (70, 108, 89, 254, 132, 343, 204, 24))
at = [x['id'] for x in state(SHOWN)['devices']].index(state('phone')['id']) * NEXT  # that of the phone
time.sleep(6)  # until the messages that pop up are gone
DEVICES, PEOPLE, FEED, MAIL, SETTINGS = tabs()
def pages(end):
    tab(DEVICES); shot('devices' + end)
    go(447, MENU + at, 1.5); shot('device' + end); back()
    go(last(BUTTONS + at - 7), BUTTONS + at, 2); shot('remote' + end); back()
    go(120, CODE, 2); shot('pair' + end); ask(SHOWN, 'pair.cancel'); time.sleep(1)
    tab(PEOPLE)
    go(395, TALK, 1.5); shot('talk' + end); back()
    tab(FEED); shot('feed' + end)
    tab(SETTINGS); shot('settings' + end)
    go(67, CALENDARS, 1.5); shot('calendars' + end); back()
    wheel(60); shot('programs' + end)


pages('')
wheel(-60); go(300, COLOURS, 1); go(300, COLOURS + 2 * COLOUR, 1)  # colours: dark
pages('-dark')
