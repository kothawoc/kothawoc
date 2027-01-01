# The pages to take, run by screenshots.py. Places are those of the English window.
def tab(x): click(x, HEIGHT - 10, 1)


def back(): click(14, 17, .8)


DEVICES, PEOPLE, FEED, MAIL, SETTINGS = 48, 160, 270, 349, 428
time.sleep(6)  # until the messages that pop up are gone
tab(DEVICES); shot('devices')
click(447, 159, 1.5); shot('device'); back()
click(257, 197, 2); shot('remote'); back()
click(120, 254, 2); shot('pair'); ask(SHOWN, 'pair.cancel'); time.sleep(1)
tab(PEOPLE); shot('people')
click(395, 132, 1.5); shot('talk'); back()
click(447, 139, 1.5); shot('person'); back()
tab(FEED); shot('feed')
click(52, 531, 1.5); shot('thread'); back()
click(350, 58, 1.5); shot('groups'); back()
tab(MAIL); shot('mail')
tab(SETTINGS); shot('settings')
click(67, 343, 1.5); shot('calendars'); back()
wheel(60); shot('programs')
