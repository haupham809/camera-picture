import UIKit
import React
import React_RCTAppDelegate
import ReactAppDependencyProvider
import Store

/// iOS 26 trở lên bắt buộc vòng đời UIScene: khởi động mà không có cảnh thì UIKit
/// dừng app ngay ("UIScene life cycle is required"). Cửa sổ và cây React giờ được
/// dựng trong SceneDelegate, còn AppDelegate chỉ khai cảnh mặc định.
@main
class AppDelegate: UIResponder, UIApplicationDelegate {
  /// React Native đọc thẳng `delegate.window` mỗi khi app trở lại từ nền hay xoay máy
  /// (RCTDeviceInfo). Thiếu thuộc tính này là app văng đúng lúc đó.
  var window: UIWindow?

  func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
  ) -> Bool {
    // Trước khi JavaScript chạy: giao dịch dở dang chỉ được phát lại ngay sau khi mở app.
    PurchaseStore.shared.start()
    return true
  }

  func application(
    _ application: UIApplication,
    configurationForConnecting connectingSceneSession: UISceneSession,
    options: UIScene.ConnectionOptions
  ) -> UISceneConfiguration {
    let config = UISceneConfiguration(name: "Default Configuration", sessionRole: connectingSceneSession.role)
    config.delegateClass = SceneDelegate.self
    return config
  }
}

class SceneDelegate: UIResponder, UIWindowSceneDelegate {
  var window: UIWindow?
  var reactNativeDelegate: ReactNativeDelegate?
  var reactNativeFactory: RCTReactNativeFactory?

  func scene(
    _ scene: UIScene,
    willConnectTo session: UISceneSession,
    options connectionOptions: UIScene.ConnectionOptions
  ) {
    guard let windowScene = scene as? UIWindowScene else { return }

    let delegate = ReactNativeDelegate()
    let factory = RCTReactNativeFactory(delegate: delegate)
    delegate.dependencyProvider = RCTAppDependencyProvider()

    reactNativeDelegate = delegate
    reactNativeFactory = factory

    window = UIWindow(windowScene: windowScene)
    (UIApplication.shared.delegate as? AppDelegate)?.window = window
    // App bị hệ điều hành tắt trong lúc người dùng ở trang Google: URL quay lại nằm ở
    // đây, và Linking.getInitialURL đọc nó từ launchOptions.
    let url = connectionOptions.urlContexts.first?.url
    factory.startReactNative(
      withModuleName: "hfoto",
      in: window,
      launchOptions: url.map { [UIApplication.LaunchOptionsKey.url: $0] }
    )
  }

  /// Với vòng đời UIScene, URL KHÔNG tới application(_:open:options:) của AppDelegate.
  func scene(_ scene: UIScene, openURLContexts contexts: Set<UIOpenURLContext>) {
    for context in contexts {
      _ = RCTLinkingManager.application(UIApplication.shared, open: context.url, options: [:])
    }
  }
}

class ReactNativeDelegate: RCTDefaultReactNativeFactoryDelegate {
  override func sourceURL(for bridge: RCTBridge) -> URL? {
    self.bundleURL()
  }

  override func bundleURL() -> URL? {
#if DEBUG
    RCTBundleURLProvider.sharedSettings().jsBundleURL(forBundleRoot: "index")
#else
    Bundle.main.url(forResource: "main", withExtension: "jsbundle")
#endif
  }
}
