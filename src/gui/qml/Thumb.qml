import QtQuick

// A small picture of a player or a notification on another device.
Image {
    id: thumb
    property string device
    property string key
    property int side: 64
    visible: status === Image.Ready
    width: side
    height: side
    sourceSize: Qt.size(2 * side, 2 * side)
    fillMode: Image.PreserveAspectFit
    onKeyChanged: {
        source = ""
        const k = key
        if (k)
            core.call("picture", { id: device, key: k }, (result, error) => {
                if (thumb && !error && k === thumb.key)
                    thumb.source = result.picture
            })
    }
}
