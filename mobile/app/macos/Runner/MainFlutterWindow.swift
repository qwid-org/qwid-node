import Cocoa
import FlutterMacOS

class MainFlutterWindow: NSWindow, NSWindowDelegate {
  override func awakeFromNib() {
    self.delegate = self
    let flutterViewController = FlutterViewController()
    self.contentViewController = flutterViewController
    self.contentMinSize = NSSize(width: 420, height: 640)
    self.setContentSize(NSSize(width: 1100, height: 760))
    self.center()

    RegisterGeneratedPlugins(registry: flutterViewController)

    // The recovery words stay out of screenshots and recordings.
    FlutterMethodChannel(
      name: "qwidchain/window",
      binaryMessenger: flutterViewController.engine.binaryMessenger
    ).setMethodCallHandler { [weak self] call, result in
      guard call.method == "setSecure", let on = call.arguments as? Bool else {
        return result(FlutterMethodNotImplemented)
      }
      self?.sharingType = on ? .none : .readOnly
      result(nil)
    }

    super.awakeFromNib()
  }

  // The close button quits the program, which may refuse while a payment is
  // sent. Closed first, the window would be gone and the program would not.
  func windowShouldClose(_ sender: NSWindow) -> Bool {
    NSApp.terminate(self)
    return false
  }
}
