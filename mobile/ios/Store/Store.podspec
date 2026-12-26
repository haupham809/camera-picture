# Tầng mua gói (StoreKit 2) đóng gói thành pod cục bộ. Vì sao là pod và vì sao phải khai
# tay trong Podfile: xem SecureStore/SecureStore.podspec.
Pod::Spec.new do |s|
  s.name         = 'Store'
  s.version      = '0.1.0'
  s.summary      = 'Mua gói dung lượng qua StoreKit 2'
  s.homepage     = 'https://github.com/PTH-IT/camera-picture'
  s.authors      = 'PTH-IT'
  s.license      = { :type => 'Proprietary',
                     :text => 'Copyright (c) 2026 PTH-IT. All rights reserved.' }
  s.source       = { :git => 'https://github.com/PTH-IT/camera-picture.git' }

  # `min_ios_version_supported` do react_native_pods.rb định nghĩa và là nguồn
  # sự thật khi pod được cài từ Podfile của React Native. Bản dự phòng chỉ dùng
  # khi ai đó lint podspec này một mình, ngoài ngữ cảnh đó.
  s.platforms    = { :ios => defined?(min_ios_version_supported) ? min_ios_version_supported : '15.1' }
  s.swift_version = '5.0'

  # Chỉ file ở thư mục này, KHÔNG đệ quy: README.md và podspec không phải mã
  # nguồn, và thư mục con trong tương lai phải được thêm vào đây một cách có ý
  # thức chứ không lọt vào build một cách tình cờ.
  s.source_files = '*.{swift,h,m,mm}'

  s.dependency 'React-Core'
  s.frameworks = 'StoreKit'
end
