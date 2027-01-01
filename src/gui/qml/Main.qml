import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ApplicationWindow {
    id: window
    width: 480
    height: 720
    minimumWidth: 320
    minimumHeight: 420
    title: "PersonalSync"
    visible: false // main.cpp decides
    LayoutMirroring.enabled: language.mirrored
    LayoutMirroring.childrenInherit: true

    readonly property var s: core.state
    readonly property color good: theme.dark ? "#4cc38a" : "#1e7d52"
    readonly property color bad: theme.dark ? "#ff8a80" : "#c0392b"
    readonly property string phase: s.pair ? s.pair.phase : ""

    // Shows a problem for a while.
    function say(text) {
        message.text = text
        toast.open()
        hide.restart() // also if one was open already
    }

    // Asks the core, and shows what goes wrong.
    function ask(what, args, done) {
        core.call(what, args || {}, (result, error) => {
            if (error)
                say(error)
            else if (done)
                done(result)
        })
    }

    // A question on another device's behalf must be seen at once.
    onPhaseChanged: {
        if (phase !== "" && !(stack.currentItem instanceof PairPage))
            stack.push(pairPage)
        else if (phase === "" && stack.currentItem instanceof PairPage)
            stack.pop() // cancelled, perhaps by the command line
        if (phase === "ask" && !visible)
            show()
    }

    // Somebody wants to see this screen, and waits.
    readonly property var screenAsk: (s.screenAsks || [])[0] || null
    readonly property string screenAskId: screenAsk ? screenAsk.id + (screenAsk.hands ? " control" : screenAsk.sound ? " sound" : " ") : ""
    onScreenAskIdChanged: {
        if (screenAskId === "") {
            screenDialog.close()
            return
        }
        screenDialog.device = screenAsk.id
        screenDialog.kind = screenAsk.hands ? "control" : screenAsk.sound ? "sound" : ""
        screenDialog.question = screenAskId
        screenDialog.name = screenAsk.name
        screenDialog.open()
        if (!visible)
            show()
    }

    header: ToolBar {
      contentHeight: bars.implicitHeight
      ColumnLayout {
        id: bars
        anchors.fill: parent
        spacing: 0
        Repeater {
            model: window.s.watchers || []
            RowLayout {
                required property var modelData
                Layout.leftMargin: 10
                Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: (modelData.hands ? modelData.sound ? qsTr("%1 sees this screen, hears it, and can click and type") : qsTr("%1 sees this screen and can click and type") : modelData.sound ? qsTr("%1 sees and hears this screen") : qsTr("%1 sees this screen")).arg(modelData.name) }
                Button { flat: !core.desktop; text: qsTr("Stop"); Accessible.name: qsTr("Stop showing the screen to %1").arg(modelData.name); onClicked: window.ask("screen.stop", { id: modelData.id }) }
            }
        }
        Repeater {
            model: window.s.screenOffers || []
            RowLayout {
                required property var modelData
                Layout.leftMargin: 10
                Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: qsTr("%1 shows you their screen").arg(modelData.name) }
                Button { flat: !core.desktop; text: qsTr("See it"); onClicked: window.watch(modelData.id, modelData.name) }
                Button { flat: !core.desktop; text: qsTr("No"); Accessible.name: qsTr("Do not look at the screen of %1").arg(modelData.name); onClicked: window.ask("screen.decline", { id: modelData.id }) }
            }
        }
        RowLayout {
            ToolButton {
                text: language.mirrored ? "\u203a" : "\u2039"
                visible: stack.depth > 1
                Accessible.name: qsTr("Back")
                onClicked: stack.goBack()
            }
            Label {
                Layout.fillWidth: true
                Layout.margins: 10
                horizontalAlignment: Text.AlignLeft
                elide: Text.ElideRight
                font.bold: true
                textFormat: Text.PlainText // others choose the names of groups
                text: stack.depth > 1 ? (stack.currentItem.title || "") : (window.s.name || "PersonalSync")
            }
        }
      }
    }

    // As wide as its text needs, as the longest ones would be cut off otherwise.
    component Tab: TabButton { width: (tabs.width - tabs.spacing * (tabs.count - 1)) * implicitWidth / Math.max(1, tabs.needed) }
    footer: TabBar {
        id: tabs
        implicitWidth: 100 // the window has it as wide as itself
        readonly property real needed: contentChildren.reduce((n, t) => n + t.implicitWidth, 0)
        visible: stack.depth === 1 && core.problem === "" && !core.busy
        Tab { text: qsTr("Devices") }
        Tab { text: window.news ? qsTr("People (%1)").arg(window.news) : qsTr("People") }
        Tab { text: window.newPosts ? qsTr("Feed (%1)").arg(window.newPosts) : qsTr("Feed") }
        Tab { text: window.s.held > 0 ? qsTr("Mail (%1)").arg(window.s.held) : qsTr("Mail") }
        Tab { text: qsTr("Settings") }
    }

    StackView {
        id: stack
        anchors.fill: parent
        visible: core.problem === "" && !core.busy
        initialItem: StackLayout {
            currentIndex: tabs.currentIndex
            DevicesPage {}
            PeoplePage {}
            FeedPage {}
            MailPage {}
            SettingsPage {}
        }

        function goBack() {
            if (currentItem.leave)
                currentItem.leave()
            pop()
        }
    }

    ColumnLayout {
        anchors.centerIn: parent
        width: parent.width - 48
        visible: core.problem !== "" && !core.busy
        spacing: 12
        Note {
            Layout.fillWidth: true
            font.bold: true
            text: core.locked ? qsTr("PersonalSync is locked") : qsTr("PersonalSync cannot run")
        }
        Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: core.problem }
        Note { Layout.fillWidth: true; visible: core.locked; text: qsTr("Unlock your system's wallet or keyring and try again, or enter the recovery code.") }
        TextField {
            id: code
            Layout.fillWidth: true
            visible: core.locked
            placeholderText: qsTr("Recovery code")
            Accessible.name: placeholderText
            onAccepted: core.unlock(text)
        }
        RowLayout {
            visible: core.locked
            Button { text: code.text ? qsTr("Unlock") : qsTr("Try again"); onClicked: core.unlock(code.text) }
            Button { flat: true; text: qsTr("Lost both?"); onClicked: startOver.open() }
        }
    }

    ColumnLayout {
        anchors.centerIn: parent
        width: parent.width - 48
        visible: core.busy
        spacing: 12
        BusyIndicator { Layout.alignment: Qt.AlignHCenter; running: core.busy }
        Note { Layout.fillWidth: true; horizontalAlignment: Text.AlignHCenter; text: qsTr("Just a moment. With many files this can take a while.") }
    }

    Connections {
        target: core
        function onSaid(text) { window.say(text) }
        function onDial(number) { dialDialog.number = number; dialDialog.open() }
    }

    Connections {
        target: core
        enabled: !hasTray
        function onNote(from, title, text) { say((from ? from + ": " : "") + title + (text ? "\n" + text : "")) }
    }

    // The back button of a phone.
    onClosing: close => {
        if (!core.desktop && stack.depth > 1) {
            close.accepted = false
            stack.goBack()
        }
    }

    Dialog {
        id: screenDialog
        property string device
        property string name
        property string question
        property string kind
        readonly property bool hands: kind === "control"
        readonly property bool sound: kind === "sound"
        function answer(yes) { window.ask("screen.answer", { id: device, kind: kind, yes: yes }) }
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        modal: true
        title: hands ? qsTr("Let them click and type here?") : sound ? qsTr("Let them hear it too?") : qsTr("Show your screen?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: (screenDialog.hands ? qsTr("%1 wants to use your mouse and keyboard.") : screenDialog.sound ? qsTr("%1 wants to hear what plays here.") : qsTr("%1 wants to see it.")).arg(screenDialog.name) }
            Note { Layout.fillWidth: true; text: screenDialog.hands ? qsTr("They can then do anything here that you can, also open, send and delete things, until you stop it. Only allow it for somebody you trust and have just talked to. Your desktop may ask as well.") : screenDialog.sound ? qsTr("That is what this device plays, on a computer also calls, but not your microphone. It ends with the screen.") : qsTr("Everything on your screen is shown until you stop it, also messages and passwords that appear. This window shows a button to stop. They cannot click or type here.") }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("No"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: screenDialog.kind !== "" ? qsTr("Allow") : qsTr("Show it"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: sound ? core.allowSound(device, (r, error) => { if (error) window.say(error) }) : answer(true)
        onRejected: if (window.screenAskId === question) answer(false)
    }

    Dialog {
        id: offerDialog
        property string device
        property string name
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        modal: true
        title: qsTr("Show your screen?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: qsTr("%1 can then see everything on your screen, also messages and passwords that appear, until you stop it. They have a minute to accept.").arg(offerDialog.name) }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Cancel"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: qsTr("Show it"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: window.ask("screen.offer", { id: device }, () => window.say(qsTr("Offered. A line above shows when they see it.")))
    }

    // A link with a telephone number was opened. Any web page can have one, so nothing is
    // called without a click here.
    Dialog {
        id: dialDialog
        property string number
        readonly property var phones: (window.s.devices || []).filter(d => !!d.phone)
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        modal: true
        title: qsTr("Call this number?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; wrapMode: Text.WrapAnywhere; text: dialDialog.number }
            Note { Layout.fillWidth: true; visible: dialDialog.phones.length === 0; text: qsTr("No phone is connected that lets this device make calls. That is switched on at the phone, on the page about this device.") }
            Repeater {
                model: dialDialog.phones
                Button {
                    required property var modelData
                    Layout.fillWidth: true
                    text: qsTr("Call with %1").arg(window.plain(modelData.name))
                    onClicked: {
                        window.ask("call.do", { id: modelData.id, action: "dial", number: dialDialog.number })
                        dialDialog.close()
                    }
                }
            }
            Note { Layout.fillWidth: true; visible: dialDialog.phones.length > 0; minor: true; text: qsTr("You speak on the phone.") }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Cancel"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
        }
    }

    // What is shown as a link can lead elsewhere, so the address is shown first.
    Dialog {
        id: linkDialog
        property string address
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        modal: true
        title: qsTr("Open this link?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; wrapMode: Text.WrapAnywhere; text: linkDialog.address }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("It opens in your usual program, not through Tor unless that uses it. The site can see your internet address.") }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Cancel"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: qsTr("Copy"); DialogButtonBox.buttonRole: DialogButtonBox.ActionRole; onClicked: { core.copy(linkDialog.address); linkDialog.close() } }
            Button { text: qsTr("Open"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: if (!core.openLink(address)) window.say(qsTr("No program could open it."))
    }
    Dialog {
        id: startOver
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        modal: true
        title: qsTr("Start again as a new device?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; text: qsTr("If neither the wallet nor the recovery code can be had back, this device can start with a new identity. Then link it with your other devices again, and remove the old one there.\n\nNothing is deleted. Files that are not encrypted stay in place. The rest is moved to a folder named \"locked\" with today's date, in case the key turns up.") }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Cancel"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: qsTr("Start again"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: core.startOver()
    }

    Component { id: deletedPage; DeletedPage {} }
    Component { id: elsewherePage; ElsewherePage {} }
    Component { id: pairPage; PairPage {} }
    Component { id: accountPage; AccountPage {} }
    Component { id: tunnelPage; TunnelPage {} }
    Component { id: portsPage; PortsPage {} }
    Component { id: remotePage; RemotePage {} }
    Component { id: watchPage; WatchPage {} }
    Component { id: notesPage; NotesPage {} }
    Component { id: appsPage; AppsPage {} }
    Component { id: textsPage; TextsPage {} }
    Component { id: devicePage; DevicePage {} }
    Component { id: personPage; PersonPage {} }
    Component { id: groupsPage; GroupsPage {} }
    Component { id: groupPage; GroupPage {} }
    Component { id: editGroupPage; EditGroupPage {} }
    Component { id: composePage; ComposePage {} }
    Component { id: threadPage; ThreadPage {} }
    Component { id: askPage; AskPage {} }
    Component { id: talkPage; TalkPage {} }
    Component { id: mePage; MePage {} }
    Component { id: collectionsPage; CollectionsPage {} }
    Component { id: licencesPage; LicencesPage {} }

    function about(device) { stack.push(devicePage, { deviceId: device.id }) }
    // From the tray, where only a note can tell what became of it.
    // From the menu of the tray, where the window may not be seen.
    function sendClip(id: string, name: string) {
        giveClip(id, (r, error) => core.note("", error ? qsTr("The clipboard was not sent") : qsTr("The clipboard was sent to %1").arg(name), error || ""))
    }
    function giveClip(id, done) {
        if (!core.desktop && core.pasted() === "") {
            core.sendPasted(id)
            return
        }
        core.call("clipboard.send", { id: id, action: "current", text: core.pasted(), picture: core.desktop ? core.pastedPicture() : "" }, done)
    }
    function apps() { stack.push(appsPage) }
    function texts(id: string, m) { stack.push(textsPage, m ? { deviceId: id, thread: m.thread, who: m.group || m.name || m.number, number: m.group ? "" : m.number, group: !!m.group } : { deviceId: id }) }
    function person(p) { stack.push(personPage, { personId: p.id }) }
    function talk(p) { stack.push(talkPage, { personId: p.id }) }
    readonly property int news: (s.me ? s.me.requests.length : 0) + (s.asked || []).length + (s.people || []).reduce((n, p) => n + p.unread, 0)
    readonly property int newPosts: (s.groups || []).reduce((n, g) => n + (g.subscribed ? g.unread : 0), 0)
    function groups() { stack.push(groupsPage) }
    function group(g) { stack.push(groupPage, { group: g }) }
    function editGroup(g) { stack.push(editGroupPage, { group: g }) }
    function compose(id) { stack.push(composePage, { group: id }) }
    function thread(p) { stack.push(threadPage, { group: p.group, key: p.key }) }
    function follow(link) { linkDialog.address = link; linkDialog.open() }
    function askWriter(p) { stack.push(askPage, { post: p }) }
    function myCard() { stack.push(mePage) }
    function collections() { stack.push(collectionsPage) }
    function notes(device) { stack.push(notesPage, { device: device }) }
    function offerScreen(id: string, name: string) { offerDialog.device = id; offerDialog.name = name; offerDialog.open() }
    function watch(id: string, name: string) { stack.push(watchPage, { deviceId: id, name: name }) }
    function control(device) { stack.push(remotePage, { device: device }) }
    function tunnels() { stack.push(tunnelPage) }
    function ports() { stack.push(portsPage) }
    property var draft: ({}) // of a post
    function size(b) {
        return b >= 1e9 ? qsTr("%1 GB").arg((b / 1e9).toFixed(1)) : b >= 1e6 ? qsTr("%1 MB").arg((b / 1e6).toFixed(1)) : qsTr("%1 kB").arg(Math.ceil(b / 1000))
    }
    // Pictures in posts, so that they do not come again with each change.
    property var pictures: ({})
    function remember(ref, data) {
        if (Object.keys(pictures).length >= 40)
            pictures = {}
        pictures[ref] = data
    }
    function keepFile(ref) { ask("file.keep", { key: ref }, () => say(qsTr("It is with your downloads."))) }
    function picture(file, source) { pictureDialog.file = file; pictureDialog.source = source; pictureDialog.open() }
    Dialog {
        id: pictureDialog
        property var file: ({})
        property alias source: large.source
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: parent.width - 16
        height: parent.height - 16
        modal: true
        padding: 8
        contentItem: Image {
            id: large
            fillMode: Image.PreserveAspectFit
            Accessible.role: Accessible.Graphic
            Accessible.name: pictureDialog.file.name || ""
            TapHandler { onTapped: pictureDialog.close() }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Save"); DialogButtonBox.buttonRole: DialogButtonBox.ActionRole; onClicked: window.keepFile(pictureDialog.file.ref) }
            Button { text: qsTr("Close"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
        }
    }
    Loader { id: picker; active: !core.desktop; Component.onCompleted: if (active) setSource("PhonePicker.qml") }
    Loader { active: !core.desktop; Component.onCompleted: if (active) setSource("PhoneColours.qml", { on: window }) }
    Connections { target: core; function onWantsFiles() { if (picker.item) picker.item.open() } }
    function licences() { stack.push(licencesPage) }
    function elsewhere(folder) { stack.push(elsewherePage, { folder: folder || "" }) }
    function deleted() { stack.push(deletedPage) }
    function addAccount() { stack.push(accountPage) }
    function pair(how, friend) {
        stack.push(pairPage, { reading: how === "read", friend: friend === true })
        if (how === "show")
            ask("pair.show", { kind: friend ? "friend" : "" })
    }
    function back() { stack.goBack() }
    // For buttons and the like, which cannot be told that a text is plain: a name such as
    // "<img src=...>" would be taken for a picture on the net, and Qt crashes with that.
    function plain(text) { return String(text || "").replace(/</g, "<\u200b") }
    // For answers that come late, when the user may have gone on to another page.
    function leave(page) {
        if (stack.currentItem !== page)
            return false
        back()
        return true
    }

    Popup {
        id: toast
        x: 16
        // Not over the field for writing, and its button.
        readonly property Item bar: stack.currentItem && stack.currentItem.footer && stack.currentItem.footer.visible ? stack.currentItem.footer : null
        y: parent.height - height - 16 - (bar ? bar.height : 0)
        width: parent.width - 32
        padding: 14
        closePolicy: Popup.CloseOnPressOutside | Popup.CloseOnEscape
        contentItem: Note { id: message; textFormat: Text.PlainText; TapHandler { onTapped: toast.close() } }
        Timer { id: hide; interval: 8000; onTriggered: toast.close() }
    }
}
