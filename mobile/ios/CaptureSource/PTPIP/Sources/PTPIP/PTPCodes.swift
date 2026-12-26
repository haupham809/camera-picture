import Foundation

// Mã số của PTP chuẩn (ISO 15740). Không có mã riêng của Nikon nào ở đây: mọi thứ app cần
// đều có thao tác chuẩn tương ứng, và app chỉ gọi thao tác mà máy tự khai trong DeviceInfo.
// Giả định về cách thân máy Nikon cư xử được ghi "GIẢ ĐỊNH" ngay tại chỗ dùng, và gom lại
// trong docs/thu-may-anh.md. CHƯA giả định nào được thử với máy thật.

enum PTPOperation {
    static let getDeviceInfo: UInt16 = 0x1001
    static let openSession: UInt16 = 0x1002
    static let closeSession: UInt16 = 0x1003
    static let getStorageIDs: UInt16 = 0x1004
    static let getStorageInfo: UInt16 = 0x1005
    static let getObjectHandles: UInt16 = 0x1007
    static let getObjectInfo: UInt16 = 0x1008
    static let getObject: UInt16 = 0x1009
    static let getThumb: UInt16 = 0x100A
    static let initiateCapture: UInt16 = 0x100E
    static let getDevicePropValue: UInt16 = 0x1015
    static let getPartialObject: UInt16 = 0x101B
}

enum PTPResponseCode {
    static let ok: UInt16 = 0x2001
    static let operationNotSupported: UInt16 = 0x2005
    static let invalidObjectHandle: UInt16 = 0x2009
    static let storeNotAvailable: UInt16 = 0x2013
    static let accessDenied: UInt16 = 0x200F
    static let noThumbnail: UInt16 = 0x2010
    static let deviceBusy: UInt16 = 0x2019
    static let sessionAlreadyOpen: UInt16 = 0x201E
    static let transactionCancelled: UInt16 = 0x201F
}

enum PTPEventCode {
    static let cancelTransaction: UInt16 = 0x4001
    static let objectAdded: UInt16 = 0x4002
    static let storeAdded: UInt16 = 0x4004
    static let storeRemoved: UInt16 = 0x4005
    static let devicePropChanged: UInt16 = 0x4006
    static let deviceReset: UInt16 = 0x400B
}

enum PTPProperty {
    static let batteryLevel: UInt16 = 0x5001
    static let fNumber: UInt16 = 0x5007
    static let focalLength: UInt16 = 0x5008
    static let exposureTime: UInt16 = 0x500D
    static let exposureIndex: UInt16 = 0x500F
}

enum PTPFormat {
    static let association: UInt16 = 0x3001
}

enum PTPError: Error, Equatable {
    /// InitFail lý do 1: máy không chấp nhận điện thoại này (thường là chưa ghép đôi).
    case rejected
    /// InitFail lý do 2: máy đang phục vụ thiết bị khác.
    case hostBusy
    /// InitFail với lý do khác.
    case initFailed(UInt32)
    case localNetworkDenied
    case unreachable(String)
    case connectionLost(String)
    case timedOut
    /// Máy gửi thứ không đúng giao thức. Sau lỗi này luồng byte không còn tin được.
    case malformed(String)
    /// Máy trả lời bằng một mã lỗi; kết nối vẫn dùng tiếp được.
    case response(UInt16)
    case tooLarge
    /// Dữ liệu nhận được ngắn hơn số máy đã khai.
    case truncated
    case cancelled

    /// Lỗi làm hỏng cả kết nối, khác với lỗi của riêng một giao dịch.
    var isFatal: Bool {
        switch self {
        case .connectionLost, .timedOut, .malformed: return true
        default: return false
        }
    }
}
