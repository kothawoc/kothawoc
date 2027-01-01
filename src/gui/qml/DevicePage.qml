import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// All about one of the other devices, and what it may do with this one.
ScrollView {
    id: page
    property string deviceId
    readonly property bool films: core.state.filming === deviceId // for it
    readonly property var device: (core.state.devices || []).find(d => d.id === deviceId) || ({ via: [] })
    readonly property string title: device.name || ""
    readonly property bool sounding: device.heard === true || device.hears === true
    readonly property bool linked: device.via.length > 0
    contentWidth: availableWidth
    // Removed, here or on another device.
    onDeviceChanged: if (!device.id && core.state.devices) window.leave(page)
    StackView.onActivated: deviceChanged()

    component Section: Card { Layout.fillWidth: true; Layout.leftMargin: 12; Layout.rightMargin: 12 }
    component Switch2: Tick {
        id: box
        property bool on
        signal changed(bool yes)
        Layout.fillWidth: true
        checked: on
        onToggled: { changed(checked); checked = Qt.binding(() => box.on) } // shows what is so
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        Item { Layout.preferredHeight: 1 }

        Section {
            RowLayout {
                TextField { id: note; Layout.fillWidth: true; maximumLength: 200; placeholderText: qsTr("Show a message there"); Accessible.name: placeholderText; onAccepted: send.clicked() }
                Button {
                    id: send
                    text: qsTr("Send")
                    enabled: note.text.trim() !== ""
                    onClicked: window.ask("notify", { id: page.deviceId, title: note.text }, r => {
                        if (r[0].later)
                            window.say(qsTr("%1 is not connected. It is shown there if it connects within 3 days.").arg(r[0].device))
                        if (r[0].problem)
                            window.say(qsTr("Not shown on %1: %2").arg(r[0].device).arg(r[0].problem))
                        else
                            note.clear()
                    })
                }
            }
            RowLayout {
                visible: page.linked && page.device.canRing === true
                Button { Layout.fillWidth: true; text: qsTr("Make it ring, to find it"); onClicked: window.ask("find", { id: page.deviceId, yes: true }, () => window.say(qsTr("It rings."))) }
                Button { text: qsTr("Stop"); Accessible.name: qsTr("Stop ringing"); onClicked: window.ask("find", { id: page.deviceId }) }
            }
            Switch2 {
                text: qsTr("Show its notifications here")
                on: page.device.muted !== true
                onChanged: yes => window.ask("mute", { id: page.deviceId, yes: !yes })
            }
        }

        Section {
            visible: !!page.device.phone
            Note { font.bold: true; text: qsTr("Calls and texts") }
            RowLayout {
                TextField {
                    id: number
                    property var found: []
                    readonly property bool usable: /^\+?[0-9 ()\/.-]{2,}$/.test(text.trim())
                    Layout.fillWidth: true
                    placeholderText: qsTr("Name or number")
                    Accessible.name: placeholderText
                    onTextEdited: core.call("people", { text: text }, r => found = r || [])
                }
                Button { text: qsTr("Call"); enabled: number.usable; onClicked: window.ask("call.do", { id: page.deviceId, action: "dial", number: number.text }, () => number.clear()) }
            }
            Repeater {
                model: number.text === "" ? [] : number.found
                Button {
                    required property var modelData
                    readonly property var kinds: ({ cell: qsTr("mobile"), home: qsTr("home"), work: qsTr("work") })
                    Layout.fillWidth: true
                    flat: true
                    text: window.plain(modelData.name) + "  \u00b7  " + window.plain(modelData.number) + (modelData.kind ? "  \u00b7  " + kinds[modelData.kind] : "")
                    onClicked: { number.text = modelData.number; number.found = [] }
                }
            }
            RowLayout {
                TextArea { id: message; Layout.fillWidth: true; wrapMode: Text.Wrap; textFormat: Text.PlainText; placeholderText: qsTr("Text message"); Accessible.name: placeholderText; background: Rectangle { implicitHeight: 32; color: palette.base; border.color: palette.mid } }
                Button { text: qsTr("Send"); Accessible.name: qsTr("Send the text message"); enabled: number.usable && message.text.trim() !== ""; onClicked: window.ask("text", { id: page.deviceId, number: number.text, text: message.text }, () => { message.clear(); window.say(qsTr("Sent")) }) }
            }
            Switch2 {
                visible: core.state.hasMedia === true
                text: qsTr("Pause what plays here during its calls")
                on: core.state.keepPlaying !== true
                onChanged: yes => window.ask("calls.keepplaying", { yes: !yes })
            }
        }

        Section {
            visible: page.device.texts === true && page.device.via.length > 0
            Button { Layout.fillWidth: true; text: qsTr("Read its text messages"); onClicked: window.texts(page.deviceId, null) }
        }

        Section {
            visible: core.state.hasMirror === true || core.state.hasCalls === true
            Note { font.bold: true; text: qsTr("What it may do with this phone") }
            Switch2 {
                visible: core.state.hasMirror === true
                text: qsTr("See its notifications")
                on: page.device.mayMirror === true
                onChanged: yes => {
                    window.ask("mirror.allow", { id: page.deviceId, yes: yes })
                    if (yes)
                        core.askForNotes()
                }
            }
            Note { visible: core.state.hasMirror === true; Layout.fillWidth: true; minor: true; text: qsTr("Those of all apps, with their text. It can also dismiss and reply to them. Android asks you to switch this on in its settings.") }
            Button { visible: core.state.hasMirror === true && page.device.mayMirror === true; text: qsTr("Choose apps"); onClicked: window.apps() }
            Switch2 {
                visible: core.state.hasCalls === true
                text: qsTr("See and make calls, and send texts")
                on: page.device.mayCall === true
                onChanged: yes => {
                    window.ask("calls.allow", { id: page.deviceId, yes: yes })
                    if (yes)
                        core.askForCalls()
                }
            }
            Note { visible: core.state.hasCalls === true; Layout.fillWidth: true; minor: true; text: qsTr("It shows who is calling, and can answer, reject and make calls, and send text messages. That may cost money. You speak on this phone.") }
            Switch2 {
                visible: core.state.hasTexts === true
                text: qsTr("Read text messages")
                on: page.device.mayTexts === true
                onChanged: yes => {
                    window.ask("texts.allow", { id: page.deviceId, yes: yes })
                    if (yes)
                        core.askForTexts()
                }
            }
            Note { visible: core.state.hasTexts === true; Layout.fillWidth: true; minor: true; text: qsTr("All that are on this phone, older ones too. Such messages often have codes for logging in, so only allow it for a device that nobody else uses.") }
        }

        Section {
            id: sharing
            property bool may: core.mayUseHands()
            readonly property bool offered: core.state.canShare === true && (page.device.hasHands === true || !!page.device.side)
            Note { font.bold: true; text: qsTr("Mouse and keyboard") }
            Switch2 {
                text: core.desktop ? qsTr("Let it control this computer") : qsTr("Let it control this phone")
                on: page.device.mayControl === true
                onChanged: yes => {
                    window.ask("control.allow", { id: page.deviceId, yes: yes })
                    sharing.may = core.mayUseHands()
                    if (yes && !sharing.may)
                        core.askForHands()
                }
            }
            Connections { target: Application; function onStateChanged() { sharing.may = core.mayUseHands() } }
            ColumnLayout {
                visible: !sharing.may && page.device.mayControl === true
                Layout.fillWidth: true
                Note { Layout.fillWidth: true; text: qsTr("Android has to allow it too: in its settings for accessibility, choose PersonalSync and switch it on.") }
                Button { text: qsTr("Open these settings"); onClicked: core.askForHands() }
                Note { Layout.fillWidth: true; minor: true; text: qsTr("If Android calls that a restricted setting, it is because PersonalSync did not come from a store. Open the page about the app, then its menu (three dots) at the top, and choose \"Allow restricted settings\". That entry only appears after the first try.") }
                Button { text: qsTr("Open the page about the app"); onClicked: core.openAppInfo() }
            }
            Note { Layout.fillWidth: true; minor: true; text: core.desktop ? qsTr("It can then use the pointer and keyboard, as if somebody sat here. Your desktop may also ask, the first time.") : qsTr("It can then tap, swipe and type here, as if somebody held the phone.") }
            Label { visible: sharing.offered; text: qsTr("Use this mouse and keyboard there too") }
            ComboBox {
                visible: sharing.offered
                Layout.fillWidth: true
                Accessible.name: qsTr("Where its screen is")
                readonly property var sides: ["", "left", "right", "above", "below"]
                model: [qsTr("No"), qsTr("Its screen is to the left"), qsTr("Its screen is to the right"), qsTr("Its screen is above"), qsTr("Its screen is below")]
                currentIndex: Math.max(0, sides.indexOf(page.device.side || ""))
                onActivated: i => window.ask("share", { id: page.deviceId, side: sides[i] })
            }
            Note { visible: sharing.offered; Layout.fillWidth: true; minor: true; text: qsTr("Push the pointer over that edge of the screen to go there. That computer has to let this one control it. If the pointer is stuck, press Super+Shift+Esc.") }
            Note { visible: text !== ""; Layout.fillWidth: true; textFormat: Text.PlainText; text: core.state.canShare === true && core.state.shareProblem ? qsTr("It does not work now: %1. Choose the side again to retry.").arg(core.state.shareProblem) : "" }
        }

        Section {
            visible: core.state.hasScreen === true || core.state.canWatch === true && page.device.hasScreen === true
            Note { font.bold: true; text: qsTr("Screen") }
            Button {
                visible: core.state.canWatch === true && page.device.hasScreen === true
                Layout.fillWidth: true
                text: qsTr("See its screen")
                onClicked: window.watch(page.deviceId, page.device.name)
            }
            Button {
                visible: core.state.hasScreen === true
                Layout.fillWidth: true
                enabled: (page.device.via || []).length > 0
                text: qsTr("Show this screen there")
                onClicked: window.offerScreen(page.deviceId, page.device.name)
            }
            Switch2 {
                visible: core.state.hasScreen === true
                text: qsTr("Let it see this screen at any time")
                on: page.device.mayScreen === true
                onChanged: yes => window.ask("screen.allow", { id: page.deviceId, yes: yes })
            }
            Note { visible: core.state.hasScreen === true; Layout.fillWidth: true; minor: true; text: core.desktop ? qsTr("Also when nobody is here to agree. Otherwise you are asked each time.") + (core.state.desktopAsks === true ? " " + qsTr("Your desktop asks too, as soon as you switch this on. Tick its box to allow it in later sessions as well, or it asks each time.") : "") : qsTr("Android asks each time all the same.") }
        }

        Section {
            visible: core.state.hasCamera === true && page.device.takesCamera === true || page.films || page.device.isCamera === true
            Note { font.bold: true; text: qsTr("Camera") }
            Button {
                visible: !page.films && core.state.hasCamera === true && page.device.takesCamera === true
                Layout.fillWidth: true
                text: qsTr("Use the camera of this phone there")
                onClicked: core.giveCamera(page.deviceId, (r, error) => { if (error) window.say(error) })
            }
            Button {
                visible: page.films
                Layout.fillWidth: true
                text: qsTr("Front or back")
                onClicked: window.ask("camera", { action: "turn" })
            }
            Button {
                visible: page.films || page.device.isCamera === true
                Layout.fillWidth: true
                text: page.films ? qsTr("Switch the camera off") : qsTr("End the camera of %1").arg(page.device.name)
                onClicked: window.ask("camera", { id: page.deviceId, action: "stop" })
            }
            Note {
                Layout.fillWidth: true
                minor: true
                textFormat: Text.PlainText
                text: page.device.isCamera === true ? qsTr("Programs here can choose it as a camera, with the name %1.").arg(page.device.name) : qsTr("Programs there can then choose it as a webcam. It can only be switched on here, and without sound.")
            }
        }

        Section {
            visible: core.state.hasSound === true || core.state.hasSpeaker === true && page.device.hasSound === true
            Note { font.bold: true; text: qsTr("Sound") }
            Button {
                visible: core.state.hasSpeaker === true && page.device.hasSound === true && !page.sounding
                Layout.fillWidth: true
                text: qsTr("Play its sound here")
                onClicked: window.ask("sound", { id: page.deviceId, action: "play" })
            }
            Button {
                visible: core.state.hasSound === true && page.device.hasSpeaker === true && !page.sounding
                Layout.fillWidth: true
                text: qsTr("Play the sound of this device there")
                onClicked: core.giveSound(page.deviceId, (r, error) => { if (error) window.say(error) })
            }
            Button {
                visible: page.sounding
                Layout.fillWidth: true
                text: qsTr("Stop the sound")
                onClicked: window.ask("sound", { id: page.deviceId, action: "stop" })
            }
            Switch2 {
                visible: core.desktop && core.state.hasSound === true
                text: qsTr("Let it play the sound of this device when it wants")
                on: page.device.maySound === true
                onChanged: yes => window.ask("sound.allow", { id: page.deviceId, yes: yes })
            }
            Note { visible: core.state.hasSound === true; Layout.fillWidth: true; minor: true; text: core.desktop ? qsTr("It then hears all that this device plays, calls too, but not the microphone.") : qsTr("That is the sound of music, videos and games, but not of calls, nor the microphone. Android asks each time, as if for the screen, which is not sent. The phone plays it too; turn its volume down.") }
            Switch2 {
                visible: core.state.canQuiet === true
                text: qsTr("Keep this computer silent meanwhile")
                on: core.state.quiet === true
                onChanged: yes => window.ask("sound.quiet", { yes: yes })
            }
            Note { visible: core.state.canQuiet === true; Layout.fillWidth: true; minor: true; text: qsTr("For all devices, from the next time that sound is played there.") }
        }

        Section {
            visible: core.state.hasCommands === true
            Note { font.bold: true; text: qsTr("Commands") }
            Switch2 {
                text: qsTr("Let it run the commands of this computer")
                on: page.device.mayRun === true
                onChanged: yes => window.ask("commands.allow", { id: page.deviceId, yes: yes })
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Only those that you write yourself in the settings of this computer. There are %1 now.").arg((core.state.commands || []).length) }
        }

        Section {
            visible: core.state.hasMedia === true
            Note { font.bold: true; text: qsTr("Music and videos") }
            Switch2 {
                text: qsTr("Let it control what plays here")
                on: page.device.mayMedia === true
                onChanged: yes => {
                    window.ask("media.allow", { id: page.deviceId, yes: yes })
                    if (yes)
                        core.askForNotes()
                }
            }
            Note { Layout.fillWidth: true; minor: true; text: core.desktop ? qsTr("It shows what plays, and can pause it, skip, set the volume and choose the loudspeaker.") : qsTr("It shows what plays, and can pause it, skip and set the volume. Android allows this together with seeing notifications, in its settings.") }
        }

        Section {
            Note { font.bold: true; text: qsTr("Clipboard") }
            Switch2 {
                text: qsTr("Share it automatically")
                on: page.device.clipboard === true
                onChanged: yes => window.ask("clipboard.share", { id: page.deviceId, yes: yes })
            }
            Note {
                Layout.fillWidth: true
                minor: true
                text: core.desktop ? qsTr("Otherwise it is only sent when you choose \"Send clipboard\". With this, text that you copy here goes there at once. Between computers it also comes back; a phone always needs the button.")
                                   : qsTr("With this, text that you copy there comes here at once. Android does not let this app see what you copy on the phone, so that always needs \"Send clipboard\".")
            }
            Note {
                visible: page.device.clipboard === true && page.device.clipThere !== true
                Layout.fillWidth: true
                text: page.linked ? qsTr("It is not on there yet. That device asks about it.") : qsTr("That device asks about it once it is connected.")
            }
        }

        Section {
            Note { Layout.fillWidth: true; minor: true; text: page.device.fingerprint || ""; wrapMode: Text.WrapAnywhere }
            Note { Layout.fillWidth: true; text: qsTr("If you remove it, none of your devices will connect to it any longer. It keeps the files that it already has.") }
            Button { text: qsTr("Remove device"); onClicked: sure.open() }
        }
        Item { Layout.preferredHeight: 1 }
    }

    Dialog {
        id: sure
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 400)
        modal: true
        title: qsTr("Remove %1?").arg(window.plain(page.title))
        standardButtons: Dialog.Cancel
        Button { width: parent.width; text: qsTr("Remove"); onClicked: { sure.close(); window.ask("device.remove", { id: page.deviceId }) } }
    }
}
