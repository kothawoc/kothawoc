import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: page
    contentWidth: availableWidth
    readonly property var s: core.state
    property var accounts: []
    property var programs: ({})
    property var folders: ({})
    readonly property var skip: s.skip || ({ folders: [], larger: 0, except: [], waiting: 0 })
    readonly property var guard: s.protection || ({})

    function load() {
        if (!visible)
            return
        core.call("accounts", {}, r => { if (r) accounts = r })
        core.call("folders", {}, r => { if (r) folders = r })
        core.call("programs", {}, r => { if (r) programs = r })
    }
    onVisibleChanged: load()
    Timer { id: soon; interval: 400; onTriggered: page.load() }
    Connections { target: core; function onChanged() { if (!soon.running) soon.start() } }

    function size(b) {
        return b >= 1e9 ? qsTr("%1 GB").arg((b / 1e9).toFixed(1)) : b >= 1e6 ? qsTr("%1 MB").arg((b / 1e6).toFixed(1)) : qsTr("%1 kB").arg(Math.ceil(b / 1000))
    }
    function leaveOut(folders, larger) { window.ask("skip", { folders: folders, larger: larger }, page.load) }

    function service(name) {
        const l = (s.services || []).filter(x => x.name === name)
        return l.length ? (l[0].problem ? qsTr("not available, the address %1 is in use. Choose another port below.").arg(l[0].addr) : l[0].addr) : qsTr("off")
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            Note { font.bold: true; text: qsTr("This device") }
            RowLayout {
                TextField { id: name; Layout.fillWidth: true; text: page.s.name || ""; maximumLength: 40; Accessible.name: qsTr("Name") }
                Button { text: qsTr("Rename"); enabled: name.text.trim() !== "" && name.text !== page.s.name; onClicked: window.ask("rename", { name: name.text }) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("The new name is used for pairing from now on.") }
            Note { Layout.fillWidth: true; minor: true; wrapMode: Text.WrapAnywhere; text: page.s.fingerprint || "" }
            Tick { visible: core.desktop; Layout.fillWidth: true; text: qsTr("Start with the computer, in the tray"); checked: core.autostart; onToggled: core.autostart = checked }
            RowLayout {
                Note { text: qsTr("Colours") }
                ComboBox {
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Colours")
                    textRole: "text"
                    valueRole: "value"
                    model: [{ value: "system", text: qsTr("As the system") }, { value: "light", text: qsTr("Light") }, { value: "dark", text: qsTr("Dark") }]
                    currentIndex: Math.max(0, model.findIndex(m => m.value === theme.mode))
                    onActivated: theme.mode = currentValue
                }
            }
            RowLayout {
                visible: language.all.length > 1
                Note { text: qsTr("Language") }
                ComboBox {
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Language")
                    textRole: "text"
                    valueRole: "value"
                    model: [{ value: "", text: qsTr("As the system") }].concat(language.all)
                    currentIndex: Math.max(0, model.findIndex(m => m.value === language.chosen))
                    onActivated: language.chosen = currentValue
                }
            }
            Button {
                text: qsTr("Open the synced folder")
                enabled: !page.guard.encrypted || page.service("dav").startsWith("127.")
                onClicked: page.guard.encrypted ? core.openFiles((page.programs.davUser || "me") + "@" + page.service("dav") + "/files/") : core.openFolder(page.s.folder)
            }
            Note { Layout.fillWidth: true; minor: true; visible: !!page.guard.encrypted; text: qsTr("The files are encrypted, so this device's own server shows them. It needs the password below, and \"Calendars, notes and contacts\" switched on.") }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Calendars and address books") }
            Button { text: qsTr("Show them"); Accessible.name: qsTr("Show calendars and address books"); onClicked: window.collections() }
        }

        Card {
            id: battery
            property bool allowed: core.mayStayAwake()
            visible: !allowed
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("While the phone sleeps") }
            Note { Layout.fillWidth: true; text: qsTr("Android stops the connection to your devices when the phone has not been used for a while. You can allow Kothawoc to go on. That uses more of the battery.") }
            Button { text: qsTr("Allow"); onClicked: core.askToStayAwake() }
            Connections { target: Application; function onStateChanged() { battery.allowed = core.mayStayAwake() } }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Mail accounts") }
            Repeater {
                model: page.accounts
                ColumnLayout {
                    id: row
                    required property var modelData
                    Layout.fillWidth: true
                    spacing: 2
                    RowLayout {
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: row.modelData.name + (row.modelData.user ? " (" + row.modelData.user + ")" : "") }
                        Button { text: qsTr("Remove"); onClicked: { forget.name = row.modelData.name; forget.open() } }
                    }
                    Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; visible: text !== ""; text: row.modelData.problem || "" }
                    RowLayout {
                        visible: !!row.modelData.send && !row.modelData.holder
                        Label { text: qsTr("Send from") }
                        ComboBox {
                            Layout.fillWidth: true
                            readonly property var ids: ["", page.s.id].concat(page.s.devices.map(d => d.id))
                            model: [qsTr("where it was written"), qsTr("this device")].concat(page.s.devices.map(d => d.name))
                            currentIndex: Math.max(0, ids.indexOf(row.modelData.via || ""))
                            onActivated: i => window.ask("account.via", { name: row.modelData.name, id: ids[i] })
                        }
                    }
                    Note {
                        Layout.fillWidth: true
                        textFormat: Text.PlainText
                        visible: !!row.modelData.holder && row.modelData.holder !== page.s.id
                        text: qsTr("Only %1 has the password, so it fetches and sends.").arg(row.modelData.holderName || "")
                    }
                    Tick {
                        id: back
                        readonly property bool on: row.modelData.back === true
                        visible: row.modelData.imap === true
                        Layout.fillWidth: true
                        text: qsTr("Read, move and delete at the provider too")
                        checked: on
                        onToggled: {
                            window.ask("account.back", { name: row.modelData.name, yes: checked }, page.load)
                            checked = Qt.binding(() => on)
                        }
                    }
                    Note { Layout.fillWidth: true; minor: true; visible: back.visible && back.on; text: qsTr("From now on. What you delete goes to the trash there.") }
                    Tick {
                        readonly property bool on: row.modelData.holder === page.s.id
                        visible: !row.modelData.problem && (on || !row.modelData.holder)
                        Layout.fillWidth: true
                        text: qsTr("Password only on this device, which fetches and sends")
                        checked: on
                        onToggled: {
                            window.ask("account.only", { name: row.modelData.name, yes: checked }, page.load)
                            checked = Qt.binding(() => on)
                        }
                    }
                }
            }
            Button { text: qsTr("Add account"); onClicked: window.addAccount() }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("What this device does") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Your files are synced in any case. Switch off what you do not use here.") }
            Repeater {
                model: [
                    ["imap", qsTr("Mail for programs on this device")],
                    ["smtp", qsTr("Sending mail from programs on this device")],
                    ["dav", qsTr("Calendars, notes and contacts for programs")],
                    ["ldap", qsTr("Looking up contacts with LDAP")],
                    ["nntp", qsTr("Groups for newsreaders")],
                    ["matrix", qsTr("Conversations and groups for Matrix programs")],
                    ["xmpp", qsTr("The same for XMPP (Jabber) programs")],
                    ["syncthing", qsTr("Syncthing between your devices")],
                    ["tls", qsTr("Encryption for programs that insist on it")],
                    ["fetch", qsTr("Fetching mail from your accounts")],
                    ["lan", qsTr("Direct links on the local network")],
                    ["tor", qsTr("Links through Tor")]
                ]
                Tick {
                    id: box
                    required property var modelData
                    readonly property bool on: !!(page.s.features || {})[modelData[0]]
                    Layout.fillWidth: true
                    text: modelData[1]
                    checked: on
                    onOnChanged: checked = on
                    onToggled: window.ask("feature", { name: modelData[0], yes: checked })
                }
            }
            Note { Layout.fillWidth: true; visible: !!page.s.features && !page.s.features.tor && !page.s.features.lan; text: qsTr("Without either kind of link, your devices cannot reach this one.") }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Files on this device") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Folders you untick are kept by your other devices only. Files are removed here once another device has them.") }
            Repeater {
                model: Object.keys(page.folders).concat(page.skip.folders).filter((f, i, all) => all.indexOf(f) === i).sort()
                Tick {
                    id: folder
                    required property string modelData
                    readonly property bool out: page.skip.folders.indexOf(modelData) >= 0
                    Layout.fillWidth: true
                    text: modelData + (page.folders[modelData] ? " (" + page.size(page.folders[modelData].bytes) + ")" : "")
                    checked: !out
                    onToggled: {
                        const rest = page.skip.folders.filter(f => f !== modelData)
                        page.leaveOut(checked ? rest : rest.concat([modelData]), page.skip.larger || 0)
                        checked = Qt.binding(() => !out)
                    }
                }
            }
            RowLayout {
                Label { text: qsTr("Large files") }
                ComboBox {
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Large files")
                    readonly property var sizes: {
                        const l = [0, 10e6, 100e6, 1e9], now = page.skip.larger || 0
                        return l.indexOf(now) < 0 ? l.concat([now]) : l
                    }
                    model: sizes.map(b => b ? qsTr("fetch up to %1").arg(page.size(b)) : qsTr("fetch all"))
                    currentIndex: sizes.indexOf(page.skip.larger || 0)
                    onActivated: i => page.leaveOut(page.skip.folders, sizes[i])
                }
            }
            Repeater {
                model: page.skip.files || []
                RowLayout {
                    required property string modelData
                    Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.Wrap; text: qsTr("%1 is left out here").arg(modelData) }
                    Button { text: qsTr("Fetch"); onClicked: window.ask("skip.want", { name: modelData, yes: true }) }
                }
            }
            Repeater {
                model: page.skip.except
                RowLayout {
                    required property string modelData
                    Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.Wrap; text: qsTr("%1 is kept here").arg(modelData) }
                    Button { text: qsTr("Undo"); onClicked: window.ask("skip.want", { name: modelData, yes: false }) }
                }
            }
            Button {
                visible: page.skip.folders.length > 0 || page.skip.larger > 0
                text: qsTr("Files on other devices…")
                onClicked: window.elsewhere("")
            }
            Button { text: qsTr("Deleted and changed files\u2026"); onClicked: window.deleted() }
            Note { Layout.fillWidth: true; visible: page.skip.waiting > 0; text: qsTr("%1 files stay here until another device has them.").arg(page.skip.waiting) }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Protection") }
            Tick {
                id: keys
                Layout.fillWidth: true
                text: qsTr("Encrypt passwords and this device's key")
                enabled: !!page.guard.available && !page.guard.encrypted
                checked: !!page.guard.keyStore
                onToggled: { window.ask("protect", { yes: checked }); checked = Qt.binding(() => !!page.guard.keyStore) }
            }
            Note {
                Layout.fillWidth: true; minor: true
                text: page.guard.available ? qsTr("The system keeps the key for it, in its wallet or key store.") : qsTr("This system has no wallet or key store that can be used.")
            }
            Tick {
                Layout.fillWidth: true
                visible: !!page.guard.canEncrypt
                text: qsTr("Encrypt all files on this device")
                enabled: !!page.guard.keyStore || !!page.guard.encrypted
                checked: !!page.guard.encrypted
                onToggled: {
                    if (!checked)
                        window.ask("encrypt", { yes: false })
                    else
                        secret.start(true)
                    checked = Qt.binding(() => !!page.guard.encrypted)
                }
            }
            Note { Layout.fillWidth: true; minor: true; visible: !!page.guard.canEncrypt; text: qsTr("Other programs can then only open them through this device's own server. If your disk is encrypted already, you do not need this.") }
            Button { visible: !!page.guard.keyStore; text: page.guard.code ? qsTr("New recovery code") : qsTr("Make a recovery code"); onClicked: secret.start(false) }
            Note { Layout.fillWidth: true; visible: text !== ""; textFormat: Text.PlainText; text: page.guard.warning || "" }
        }

        Card {
            id: paths
            readonly property var now: page.s.direct || ({})
            property bool own: false
            function set(on) {
                const x = Object.assign({}, now, { on: on })
                window.ask("screen.direct", { direct: x })
            }
            visible: page.s.canWatch === true || page.s.hasScreen === true
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Faster screen pictures") }
            Tick {
                Layout.fillWidth: true
                text: qsTr("Look for a direct path when there is only Tor")
                checked: paths.now.on === true
                onToggled: { paths.set(checked); checked = Qt.binding(() => paths.now.on === true) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Only while a screen is shown, and if the other device has this on too. That device, and public servers that help to find the path, then learn your internet address, which Tor hides. The picture stays encrypted.") }
            Button { visible: !paths.own; enabled: paths.now.on === true; text: qsTr("Own servers…"); onClicked: paths.own = true }
            ColumnLayout {
                visible: paths.own
                Layout.fillWidth: true
                TextField { id: stun; Layout.fillWidth: true; text: (paths.now.stun || []).join(" "); placeholderText: qsTr("STUN, such as stun.example.org:3478"); Accessible.name: qsTr("STUN servers") }
                Note { Layout.fillWidth: true; minor: true; text: qsTr("If empty, some are picked at random from a list of public ones.") }
                TextField { id: turn; Layout.fillWidth: true; text: paths.now.turn || ""; placeholderText: qsTr("TURN, such as turn:example.org:3478"); Accessible.name: qsTr("TURN server") }
                TextField { id: turnUser; Layout.fillWidth: true; text: paths.now.user || ""; placeholderText: qsTr("User name"); Accessible.name: placeholderText }
                TextField { id: turnPassword; Layout.fillWidth: true; echoMode: TextInput.Password; placeholderText: qsTr("Password (empty keeps the one there is)"); Accessible.name: placeholderText }
                Tick { id: only; Layout.fillWidth: true; enabled: turn.text.trim() !== ""; text: qsTr("Always through the TURN server, so that only it learns the address"); checked: paths.now.onlyTurn === true }
                Button {
                    text: qsTr("Save")
                    onClicked: window.ask("screen.direct", { direct: { on: true, stun: stun.text.split(/[\s,]+/).filter(x => x), turn: turn.text.trim(), user: turnUser.text.trim(), password: turnPassword.text, onlyTurn: only.enabled && only.checked } }, () => { paths.own = false; window.say(qsTr("Saved")) })
                }
            }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            visible: page.s.hasCommands === true
            Note { font.bold: true; text: qsTr("Commands") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Your other devices can run these here, if you allow it for each. They cannot change them.") }
            Repeater {
                model: page.s.commands
                RowLayout {
                    id: command
                    required property var modelData
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: command.modelData.name }
                        Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; wrapMode: Text.WrapAnywhere; font.family: "monospace"; text: command.modelData.line }
                    }
                    Button { text: qsTr("Remove"); Accessible.name: qsTr("Remove %1").arg(command.modelData.name); onClicked: window.ask("command.set", { name: command.modelData.name }) }
                }
            }
            RowLayout {
                TextField { id: commandName; Layout.preferredWidth: 110; maximumLength: 60; placeholderText: qsTr("Name"); Accessible.name: qsTr("Name of the command") }
                TextField { id: commandLine; Layout.fillWidth: true; maximumLength: 4000; placeholderText: "loginctl lock-session"; Accessible.name: qsTr("Command"); onAccepted: if (addCommand.enabled) addCommand.clicked() }
                Button { id: addCommand; text: qsTr("Add"); enabled: commandName.text.trim() !== "" && commandLine.text.trim() !== ""; onClicked: window.ask("command.set", { name: commandName.text, text: commandLine.text }, () => { commandName.clear(); commandLine.clear() }) }
            }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Tunnels") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Use a program or server that only another of your devices can reach.") }
            Button { text: qsTr("Set up"); onClicked: window.tunnels() }
        }

        Card {
            Layout.margins: 12
            Layout.topMargin: 0
            Note { font.bold: true; text: qsTr("Connect other programs") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("On this device only, without encryption.") }
            GridLayout {
                columns: 2
                Layout.fillWidth: true
                component Key: Label { opacity: 0.7; Layout.alignment: Qt.AlignTop }
                component Value: Note { Layout.fillWidth: true; wrapMode: Text.WrapAnywhere }
                Key { text: qsTr("Incoming mail") } Value { text: page.service("imap") }
                Key { text: qsTr("Outgoing mail") } Value { text: page.service("smtp") }
                Key { text: qsTr("Mail user") } Value { text: page.programs.mailUser || "" }
                Key { text: qsTr("Calendars, contacts") } Value { text: (page.service("dav").startsWith("127.") ? "http://" : "") + page.service("dav") }
                Key { text: qsTr("Their user") } Value { text: page.programs.davUser || "" }
                Key { text: qsTr("LDAP") } Value { text: page.service("ldap") }
                Key { text: qsTr("LDAP user") } Value { text: page.programs.ldapUser || "" }
                Key { text: qsTr("Groups (NNTP)") } Value { text: page.service("nntp") }
                Key { text: qsTr("Newsreader user") } Value { text: page.programs.newsUser || "" }
                Key { text: qsTr("Chat (Matrix)") } Value { text: (page.service("matrix").startsWith("127.") ? "http://" : "") + page.service("matrix") }
                Key { text: qsTr("Chat user") } Value { text: page.programs.chatUser || "" }
                Key { text: qsTr("Chat (XMPP)") } Value { text: page.service("xmpp") }
                Key { text: qsTr("XMPP user") } Value { text: page.programs.xmppUser || "" }
                Key { visible: syncthing.visible; text: qsTr("Relay for Syncthing") } Value { id: syncthing; visible: !!(page.s.features || {}).syncthing; text: (page.service("syncthing").startsWith("127.") ? "relay://" : "") + page.service("syncthing") }
                Key { text: qsTr("Password") } Value { text: show.checked ? page.programs.password || "" : "\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022" }
            }
            Note { Layout.fillWidth: true; minor: true; visible: !!(page.s.features || {}).imap; text: qsTr("Mail signed by one of your contacts has the tag \"signed\", and \"suspicious\" if somebody else signed it. In Thunderbird, add tags with these names to see them.") }
            RowLayout {
                Tick { id: show; text: qsTr("Show password") }
                Button { text: qsTr("Copy password"); onClicked: core.copy(page.programs.password) }
            }
            Button { text: qsTr("Change the ports"); onClicked: window.ports() }
        }

        Card {
            visible: !core.desktop
            Layout.margins: 12
            Layout.topMargin: 0
            Note { font.bold: true; text: qsTr("Switch off") }
            Note { Layout.fillWidth: true; text: qsTr("Nothing is synced then, and no device can reach this one, until you open Kothawoc again.") }
            Button { text: qsTr("Switch off Kothawoc"); onClicked: core.switchOff() }
        }

        Button { Layout.leftMargin: 12; Layout.bottomMargin: 12; text: qsTr("Licences"); onClicked: window.licences() }
        Note { Layout.leftMargin: 12; Layout.bottomMargin: 12; text: "Kothawoc " + Qt.application.version }
    }

    Dialog {
        id: secret
        property string code
        property bool encrypt
        function start(all) {
            encrypt = all
            written.checked = false
            if (all && page.guard.code) { // that one still works
                code = ""
                open()
            } else {
                window.ask("code.new", {}, r => { code = r.code; open() })
            }
        }
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 400)
        modal: true
        closePolicy: Popup.NoAutoClose
        title: encrypt ? qsTr("Encrypt all files?") : qsTr("Recovery code")
        onClosed: code = ""
        contentItem: ColumnLayout {
            spacing: 10
            TextEdit {
                Layout.fillWidth: true
                visible: secret.code !== ""
                readOnly: true
                selectByMouse: true
                wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                font.family: "monospace"
                font.pixelSize: 14
                color: palette.text
                text: secret.code
            }
            Button { visible: secret.code !== ""; text: qsTr("Copy"); onClicked: core.copy(secret.code) }
            Note {
                Layout.fillWidth: true
                text: secret.code !== "" ? qsTr("Write it down and keep it away from this device. If the wallet is lost, only this code opens your data here. An earlier code no longer works.")
                                         : qsTr("You need your recovery code if the wallet is lost.")
            }
            Tick { id: written; Layout.fillWidth: true; text: secret.code !== "" ? qsTr("I have written it down") : qsTr("I still have it") }
        }
        footer: DialogButtonBox {
            Button { text: secret.encrypt ? qsTr("Cancel") : qsTr("Close"); enabled: secret.encrypt || written.checked; DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { visible: secret.encrypt; enabled: written.checked; text: qsTr("Encrypt"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: window.ask("encrypt", { yes: true })
    }

    Dialog {
        id: forget
        property string name
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 400)
        modal: true
        title: qsTr("Remove the account %1?").arg(name)
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; text: qsTr("It is removed on all your devices. Mail that was fetched stays, and nothing changes at the provider.") }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Keep"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: qsTr("Remove"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: window.ask("account.remove", { name: name }, page.load)
    }
}
