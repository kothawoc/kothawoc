// Finds a pairing code in camera pictures.
#pragma once

#include <QObject>
#include <QVideoSink>
#include <atomic>

class Scanner : public QObject {
    Q_OBJECT
    Q_PROPERTY(QVideoSink *videoSink READ videoSink WRITE setVideoSink NOTIFY videoSinkChanged)

public:
    using QObject::QObject;
    ~Scanner() override;
    QVideoSink *videoSink() const { return m_sink; }
    void setVideoSink(QVideoSink *sink);

    // The text of a QR code in a picture, or nothing.
    static QString read(const QImage &image);

signals:
    void videoSinkChanged();
    void found(const QString &text);

private:
    void look(const QVideoFrame &frame);
    QVideoSink *m_sink = nullptr;
    std::atomic<bool> m_busy = false;
};
