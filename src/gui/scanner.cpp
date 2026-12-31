#include "scanner.h"

#include <QImage>
#include <QThreadPool>
#include <QVideoFrame>

#if __has_include(<ZXing/ReadBarcode.h>)
#include <ZXing/ReadBarcode.h>
#else // built from source
#include <ReadBarcode.h>
#endif

Scanner::~Scanner() {
    while (m_busy)
        QThread::msleep(5);
}

void Scanner::setVideoSink(QVideoSink *sink) {
    if (m_sink == sink)
        return;
    if (m_sink)
        disconnect(m_sink, nullptr, this, nullptr);
    m_sink = sink;
    if (sink)
        connect(sink, &QVideoSink::videoFrameChanged, this, &Scanner::look);
    emit videoSinkChanged();
}

// Pictures that come while one is being looked at are skipped.
void Scanner::look(const QVideoFrame &frame) {
    if (m_busy.exchange(true))
        return;
    QThreadPool::globalInstance()->start([this, frame] {
        const QString text = read(frame.toImage());
        if (!text.isEmpty())
            emit found(text);
        m_busy = false;
    });
}

QString Scanner::read(const QImage &picture) {
    const QImage g = picture.convertToFormat(QImage::Format_Grayscale8);
    if (g.isNull())
        return {};
    ZXing::ReaderOptions o;
    o.setFormats(ZXing::BarcodeFormat::QRCode);
    const auto r = ZXing::ReadBarcode({g.constBits(), g.width(), g.height(), ZXing::ImageFormat::Lum, int(g.bytesPerLine())}, o);
    return r.isValid() ? QString::fromStdString(r.text()) : QString();
}
