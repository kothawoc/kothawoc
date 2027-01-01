# The pages to take, run by screenshots.py. Places are those of the English window.
def tab(x): click(x, HEIGHT - 10, 1)


def back(): click(14, 17, .8)


DEVICES, PEOPLE, FEED, MAIL, SETTINGS = 48, 160, 270, 349, 428
time.sleep(6)  # until the messages that pop up are gone
def pages(end):
    tab(DEVICES); shot('devices' + end)
    click(447, 159, 1.5); shot('device' + end); back()
    click(257, 197, 2); shot('remote' + end); back()
    click(120, 254, 2); shot('pair' + end); ask(SHOWN, 'pair.cancel'); time.sleep(1)
    tab(PEOPLE); shot('people' + end)
    click(395, 132, 1.5); shot('talk' + end); back()
    click(447, 139, 1.5); shot('person' + end); back()
    tab(FEED); shot('feed' + end)
    click(52, 531, 1.5); shot('thread' + end); back()
    click(350, 58, 1.5); shot('groups' + end); back()
    tab(MAIL); shot('mail' + end)
    tab(SETTINGS); shot('settings' + end)
    click(67, 343, 1.5); shot('calendars' + end); back()
    wheel(60); shot('programs' + end)


pages('')
wheel(-60); click(300, 204, 1); click(300, 204 + 2 * 24, 1)  # colours: dark
pages('-dark')
