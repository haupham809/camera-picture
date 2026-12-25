#import <React/RCTBridgeModule.h>

// Tên và thứ tự tham số PHẢI khớp thuộc tính @objc trong SecureStoreModule.swift: lệch
// thì chỉ lộ ra lúc chạy, không phải lỗi biên dịch.

@interface RCT_EXTERN_MODULE (SecureStore, NSObject)

RCT_EXTERN_METHOD(read:(RCTPromiseResolveBlock)resolve
                  rejecter:(RCTPromiseRejectBlock)reject)

RCT_EXTERN_METHOD(write:(NSString *)value
                  resolver:(RCTPromiseResolveBlock)resolve
                  rejecter:(RCTPromiseRejectBlock)reject)

RCT_EXTERN_METHOD(clear:(RCTPromiseResolveBlock)resolve
                  rejecter:(RCTPromiseRejectBlock)reject)

@end
