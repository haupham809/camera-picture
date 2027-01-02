'use strict';
// Từ điển hai ngôn ngữ của trang đặt lịch. Ngôn ngữ do máy chủ chọn theo
// Accept-Language (thẻ <html lang>); chạy rời khỏi trang thì theo navigator.
const bookingI18n = (() => {
  const MESSAGES = {
    vi: {
      network: 'Không có kết nối mạng. Hãy thử lại.',
      loadFailed: 'Chưa tải được thông tin đặt lịch. Hãy thử lại.',
      sendFailed: 'Chưa gửi được yêu cầu. Hãy thử lại.',
      lookupFailed: 'Chưa tra được trạng thái. Hãy thử lại.',
      'err.notFound': 'Không tìm thấy yêu cầu này trong link, hoặc link không còn hiệu lực.',
      'err.invalidInput': 'Dữ liệu gửi đi không hợp lệ. Hãy kiểm tra lại thông tin.',
      'err.rateLimited': 'Bạn gửi quá nhanh hoặc link đã nhận đủ yêu cầu. Hãy đợi ít phút rồi thử lại.',
      'err.forbidden': 'Thao tác này không được phép.',
      'err.state': 'Yêu cầu không còn ở trạng thái này.',
      'err.generic': 'Có lỗi xảy ra. Hãy thử lại sau ít phút.',
      nameRequired: 'Hãy nhập tên của bạn.',
      phoneRequired: 'Hãy nhập số điện thoại.',
      phoneInvalid: 'Số điện thoại không hợp lệ.',
      emailInvalid: 'Email không hợp lệ.',
      dateRequired: 'Hãy chọn ngày mong muốn.',
      dateInvalid: 'Ngày mong muốn không hợp lệ.',
      timeInvalid: 'Giờ mong muốn không hợp lệ.',
      slotRequired: 'Hãy chọn một khung giờ còn trống.',
      slotInvalid: 'Khung giờ không hợp lệ.',
      slotsTz: 'Giờ địa phương theo múi giờ studio: {p0}',
      slotsEmpty: '{p0} ngày tới chưa có khung giờ trống. Hãy thử gói khác hoặc quay lại sau.',
      slotsLoadFailed: 'Chưa tải được khung giờ trống. Hãy thử lại.',
      'err.slotFull': 'Khung giờ này vừa có người khác đặt. Hãy chọn khung giờ khác.',
      'err.slotUnavailable': 'Khung giờ này không thuộc lịch làm việc hoặc đã đóng. Hãy chọn khung giờ khác.',
      holdHeld: 'Khung giờ được giữ đến {p0} ({p1}) cho tới khi nhiếp ảnh gia xác nhận.',
      holdExpired: 'Hết hạn giữ khung giờ. Nhiếp ảnh gia sẽ liên hệ nếu khung còn trống.',
      holdConfirmed: 'Đã xác nhận — khung giờ được giữ cho bạn.',
      holdReleased: 'Khung giờ đã được giải phóng.',
      summarySlot: '{p0} · {p1} {p2} ({p3})',
      weekday1: 'Thứ Hai',
      weekday2: 'Thứ Ba',
      weekday3: 'Thứ Tư',
      weekday4: 'Thứ Năm',
      weekday5: 'Thứ Sáu',
      weekday6: 'Thứ Bảy',
      weekday7: 'Chủ nhật',
      packageRequired: 'Hãy chọn một gói dịch vụ.',
      statusPending: 'Chờ xác nhận',
      statusConfirmed: 'Đã xác nhận',
      statusCancelled: 'Đã huỷ',
      statusCompleted: 'Hoàn tất',
      pkgMeta: '{p0} phút · cọc {p1} đ',
      pkgPrice: '{p0} đ',
      summary: '{p0} · {p1}',
      summaryWithTime: '{p0} · {p1} {p2}',
      duration: '{p0} phút',
      bank: 'Ngân hàng (BIN)',
      account: 'Số tài khoản',
      accountName: 'Chủ tài khoản',
      amount: 'Số tiền',
      content: 'Nội dung chuyển khoản',
      savedHint: 'Mã yêu cầu được lưu trong trình duyệt này để bạn xem lại trạng thái.',
    },
    en: {
      network: 'Could not connect to the network. Please try again.',
      loadFailed: 'Could not load booking information. Please try again.',
      sendFailed: 'Could not send the request. Please try again.',
      lookupFailed: 'Could not check the status. Please try again.',
      'err.notFound': 'No request with this code was found in this link, or the link is no longer valid.',
      'err.invalidInput': 'Some information is invalid. Please check and try again.',
      'err.rateLimited': 'You are sending too fast or this link has received enough requests. Please wait a few minutes.',
      'err.forbidden': 'This action is not allowed.',
      'err.state': 'The request is no longer in this state.',
      'err.generic': 'Something went wrong. Please try again later.',
      nameRequired: 'Please enter your name.',
      phoneRequired: 'Please enter your phone number.',
      phoneInvalid: 'Phone number is invalid.',
      emailInvalid: 'Email is invalid.',
      dateRequired: 'Please choose a preferred date.',
      dateInvalid: 'Preferred date is invalid.',
      timeInvalid: 'Preferred time is invalid.',
      slotRequired: 'Please choose an available time slot.',
      slotInvalid: 'Time slot is invalid.',
      slotsTz: 'Local times in studio time zone: {p0}',
      slotsEmpty: 'No available time slots in the next {p0} days. Try another package or come back later.',
      slotsLoadFailed: 'Could not load available time slots. Please try again.',
      'err.slotFull': 'Someone just booked this slot. Please choose another one.',
      'err.slotUnavailable': 'This slot is not in the working schedule or is closed. Please choose another one.',
      holdHeld: 'The slot is held until {p0} ({p1}) pending confirmation by the photographer.',
      holdExpired: 'The hold on this slot has expired. The photographer will contact you if it is still available.',
      holdConfirmed: 'Confirmed — the slot is reserved for you.',
      holdReleased: 'The slot has been released.',
      summarySlot: '{p0} · {p1} {p2} ({p3})',
      weekday1: 'Monday',
      weekday2: 'Tuesday',
      weekday3: 'Wednesday',
      weekday4: 'Thursday',
      weekday5: 'Friday',
      weekday6: 'Saturday',
      weekday7: 'Sunday',
      packageRequired: 'Please choose a service package.',
      statusPending: 'Pending confirmation',
      statusConfirmed: 'Confirmed',
      statusCancelled: 'Cancelled',
      statusCompleted: 'Completed',
      pkgMeta: '{p0} min · deposit {p1} đ',
      pkgPrice: '{p0} đ',
      summary: '{p0} · {p1}',
      summaryWithTime: '{p0} · {p1} {p2}',
      duration: '{p0} min',
      bank: 'Bank (BIN)',
      account: 'Account number',
      accountName: 'Account holder',
      amount: 'Amount',
      content: 'Transfer note',
      savedHint: 'The request code is saved in this browser so you can check its status later.',
    },
  };

  function message(tag) {
    return String(tag || '').trim().toLowerCase().split(/[-_]/)[0] === 'vi' ? 'vi' : 'en';
  }

  function initialLang() {
    try {
      const tag = document.documentElement.getAttribute('lang');
      if (tag) return message(tag);
      if (navigator.language) return message(navigator.language);
    } catch { /* chạy ngoài trình duyệt: mặc định tiếng Việt */ }
    return 'vi';
  }

  let lang = initialLang();

  return {
    get lang() { return lang; },
    setLang(next) { lang = next === 'en' ? 'en' : 'vi'; },
    t(key, params) {
      const table = MESSAGES[lang] || MESSAGES.vi;
      const template = table[key] ?? MESSAGES.vi[key] ?? key;
      if (!params) return template;
      return template.replace(/\{([a-z0-9_]+)\}/gi, (match, name) =>
        Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : match);
    },
    messages: MESSAGES,
  };
})();
