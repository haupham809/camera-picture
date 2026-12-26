#import <React/RCTBridgeModule.h>

// Tên và thứ tự tham số PHẢI khớp thuộc tính @objc trong SignInModule.swift: lệch thì chỉ
// lộ ra lúc chạy, không phải lỗi biên dịch.

@interface RCT_EXTERN_MODULE (SignIn, NSObject)

RCT_EXTERN_METHOD(signIn:(NSString *)provider
                  resolver:(RCTPromiseResolveBlock)resolve
                  rejecter:(RCTPromiseRejectBlock)reject)

RCT_EXTERN_METHOD(nameDelivered:(NSString *)user)

@end
