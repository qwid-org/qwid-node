#include "_cgo_export.h"
#include <QApplication>
#include <QInputDialog>
#include <QMainWindow>
#include <QMenuBar>
#include <QMessageBox>
#include <QWebEnginePage>
#include <QWebEngineProfile>
#include <QWebEngineSettings>
#include <QWebEngineUrlRequestInterceptor>
#include <QWebEngineView>
#include <cstdlib>
#include <cstring>

namespace {
class WalletRequests final : public QWebEngineUrlRequestInterceptor {
public:
    explicit WalletRequests(QUrl origin) : origin_(origin) {}
    void interceptRequest(QWebEngineUrlRequestInfo &request) override {
        const auto url = request.requestUrl();
        request.block(url.scheme() != origin_.scheme() || url.host() != origin_.host()
                      || url.port() != origin_.port());
    }
private:
    QUrl origin_;
};

QString takeString(char *value) {
    if (!value) return {};
    QString text = QString::fromUtf8(value);
    volatile char *bytes = value;
    for (size_t n = std::strlen(value); n; --n) *bytes++ = 0;
    std::free(value);
    return text;
}

void message(QWidget *parent, const QString &text) {
    QMessageBox box(QMessageBox::Information, "Recovery words", text, QMessageBox::Ok, parent);
    box.setTextFormat(Qt::PlainText);
    box.exec();
}

enum class Action { Create, Restore, Show };
void recoveryDialog(QWidget *parent, Action action) {
    bool ok = false;
    const bool show = action == Action::Show;
    const auto number = QInputDialog::getInt(parent, "Recovery words",
        show ? "Wallet number" : "Choose an unused wallet number", 0, 0, 255, 1, &ok);
    if (!ok) return;
    auto password = QInputDialog::getText(parent, "Recovery words",
        show ? "Enter the wallet password" : "Set a password for the new wallet file",
        QLineEdit::Password, {}, &ok).toUtf8();
    if (!ok || password.isEmpty()) return;
    char *result = nullptr;
    if (show) {
        char *error = readWords(number, password.data(), &result);
        password.fill(0);
        message(parent, error ? takeString(error) : takeString(result));
        return;
    }
    auto repeat = QInputDialog::getText(parent, "Recovery words", "Repeat the new password",
                                        QLineEdit::Password, {}, &ok).toUtf8();
    const bool matches = password == repeat;
    repeat.fill(0);
    if (!ok || !matches) {
        if (ok) message(parent, "Passwords do not match.");
        return;
    }
    QString phrase;
    if (action == Action::Create) {
        if (char *error = generateWords(&result)) { message(parent, takeString(error)); return; }
        phrase = takeString(result);
        result = nullptr;
        message(parent, "Write these 24 words down in order and keep them offline.\n\n" + phrase);
    }
    auto entered = QInputDialog::getText(parent, "Recovery words",
        action == Action::Create ? "Confirm the 24 words in order" :
        "Enter the 24 words in order. Restoration uses the node’s current signature schemes. "
        "Check the resulting address against your original wallet.",
        QLineEdit::Password, {}, &ok).simplified();
    if (!ok) return;
    if (action == Action::Create && entered != phrase) {
        message(parent, "Recovery words do not match. No wallet was created.");
        return;
    }
    auto words = entered.toUtf8();
    char *error = saveWords(number, password.data(), words.data(), &result);
    password.fill(0);
    words.fill(0);
    phrase.fill(QChar());
    entered.fill(QChar());
    message(parent, error ? takeString(error) :
        QString("Wallet %1 saved. Load it in the Wallet tab.\n\nAddress: %2")
            .arg(number).arg(takeString(result)));
}
}

extern "C" void runWalletWindow(char *url) {
    int argc = 1;
    char name[] = "QWID Wallet";
    char *argv[] = {name, nullptr};
    QApplication app(argc, argv);
    QUrl origin(QString::fromUtf8(url));
    WalletRequests requests(origin);
    QWebEngineProfile profile; // Off the record, including cookies and cache.
    profile.setUrlRequestInterceptor(&requests);
    QMainWindow window;
    auto *view = new QWebEngineView(&window);
    auto *page = new QWebEnginePage(&profile, view);
    page->settings()->setAttribute(QWebEngineSettings::JavascriptCanAccessClipboard, true);
    page->settings()->setAttribute(QWebEngineSettings::JavascriptCanPaste, false);
    view->setPage(page);
    auto *menu = window.menuBar()->addMenu("Recovery words");
    menu->addAction("Create wallet with 24 words…", [&]{ recoveryDialog(&window, Action::Create); });
    menu->addAction("Show wallet’s 24 words…", [&]{ recoveryDialog(&window, Action::Show); });
    menu->addAction("Restore wallet from 24 words…", [&]{ recoveryDialog(&window, Action::Restore); });
    window.setCentralWidget(view);
    window.resize(1150, 820);
    window.setWindowTitle("QWID Wallet");
    view->load(origin);
    window.showMaximized();
    app.exec();
}
