-- Thư viện preset/LUT dùng chung trong studio.
--
-- Thêm cột scope vào bảng presets thay vì bảng mới: preset studio cùng hình dạng
-- body/hald và cùng đường kết xuất với preset cá nhân, chỉ khác phạm vi nhìn,
-- quyền quản lý và giới hạn. Mọi dòng đã có nhận mặc định 'personal' nên API và
-- dữ liệu preset cá nhân hiện có giữ nguyên hành vi.
--
-- Cột user_id vẫn là chủ dữ liệu: với studio là tài khoản gốc (studio_owner_id),
-- nên chuyển quyền chủ không phải chuyển dòng, còn xoá tài khoản gốc cascade
-- xuống như mọi tài nguyên khác của studio.
ALTER TABLE presets ADD COLUMN scope text NOT NULL DEFAULT 'personal'
    CHECK (scope IN ('personal', 'studio'));

-- Hai thư viện của cùng một studio tách nhau bằng (user_id, scope), chỉ quét
-- dòng còn sống.
CREATE INDEX presets_scope ON presets (user_id, scope) WHERE deleted_at IS NULL;
