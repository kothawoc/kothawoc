import QtCore
import QtQuick
import QtMultimedia
import PersonalSync.Camera

Item {
    id: view
    signal found(string text)
    readonly property bool usable: devices.videoInputs.length > 0

    MediaDevices { id: devices }

    CaptureSession {
        camera: Camera {
            active: view.usable && permission.status === Qt.PermissionStatus.Granted
            focusMode: isFocusModeSupported(Camera.FocusModeAutoNear) ? Camera.FocusModeAutoNear : Camera.FocusModeAuto
        }
        videoOutput: picture
    }
    CameraPermission {
        id: permission
        Component.onCompleted: if (status === Qt.PermissionStatus.Undetermined) request()
    }
    VideoOutput {
        id: picture
        anchors.fill: parent
        fillMode: VideoOutput.PreserveAspectCrop
    }
    Scanner {
        videoSink: picture.videoSink
        property string last
        onFound: text => {
            // The same picture is seen many times.
            if (text !== last && text.toUpperCase().startsWith("PERSONALSYNC:")) {
                last = text
                view.found(text)
            }
        }
    }
    Note {
        anchors.centerIn: parent
        width: parent.width - 32
        horizontalAlignment: Text.AlignHCenter
        visible: view.usable && permission.status === Qt.PermissionStatus.Denied
        text: qsTr("PersonalSync may not use the camera. You can allow it in the system settings, or paste the code.")
    }
}
