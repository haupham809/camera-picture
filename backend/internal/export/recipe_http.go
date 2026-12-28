package export

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/recipe"
)

const (
	// maxRecipesPerRun chặn một lượt xuất nhân số ảnh lên quá nhiều công thức.
	maxRecipesPerRun = 10
	// maxRecipeImages và maxRecipeJobs chặn một ZIP khổng lồ giữ hàng đợi kết xuất
	// của cả server rất lâu.
	maxRecipeImages = 100
	maxRecipeJobs   = 300
)

// SetRecipes bật các route công thức xuất. Gọi trước khi phục vụ request.
func (h *Handler) SetRecipes(repo recipe.Repo) { h.d.Recipes = repo }

// registerRecipeRoutes đăng ký các route công thức xuất và ZIP của chúng.
func (h *Handler) registerRecipeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/export-recipes", h.recipesRoute(h.listRecipes))
	mux.HandleFunc("POST /v1/export-recipes", h.recipesRoute(h.createRecipe))
	mux.HandleFunc("PUT /v1/export-recipes/{id}", h.recipesRoute(h.updateRecipe))
	mux.HandleFunc("DELETE /v1/export-recipes/{id}", h.recipesRoute(h.deleteRecipe))
	mux.HandleFunc("POST /v1/images/{id}/export-recipes", h.route(h.exportImageRecipes))
	mux.HandleFunc("POST /v1/sessions/{id}/export-recipes", h.route(h.exportSessionRecipes))
	mux.HandleFunc("GET /v1/export-runs/{id}/zip", h.route(h.exportRunZip))
}

func (h *Handler) recipesRoute(next func(w http.ResponseWriter, r *http.Request, userID, id string)) http.HandlerFunc {
	return h.d.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := h.d.UserID(r.Context())
		if !ok {
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
			return
		}
		if h.d.Recipes == nil {
			fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "công thức xuất chưa được bật")
			return
		}
		if h.d.Resolve != nil {
			ownerID, err := h.d.Resolve(r.Context(), r, userID)
			if err != nil {
				h.failErr(w, err, "recipesRoute")
				return
			}
			userID = ownerID
		}
		next(w, r, userID, r.PathValue("id"))
	})
}

type recipePayload struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	LongEdge        int                 `json:"longEdge"`
	Quality         int                 `json:"quality"`
	Watermark       string              `json:"watermark,omitempty"`
	WatermarkLogo   *recipe.LogoOptions `json:"watermarkLogo,omitempty"`
	FilenamePattern string              `json:"filenamePattern"`
	CreatedAt       time.Time           `json:"createdAt"`
	UpdatedAt       time.Time           `json:"updatedAt"`
}

func toRecipePayload(r recipe.Recipe) recipePayload {
	return recipePayload{
		ID: r.ID, Name: r.Name, LongEdge: r.LongEdge, Quality: r.Quality,
		Watermark: r.Watermark, WatermarkLogo: r.WatermarkLogo,
		FilenamePattern: r.FilenamePattern, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func (h *Handler) listRecipes(w http.ResponseWriter, r *http.Request, userID, _ string) {
	svc := recipe.NewService(h.d.Recipes, time.Now)
	list, err := svc.List(r.Context(), userID)
	if err != nil {
		h.failRecipe(w, err, "ListRecipes")
		return
	}
	out := make([]recipePayload, 0, len(list))
	for _, item := range list {
		out = append(out, toRecipePayload(item))
	}
	respond(w, http.StatusOK, map[string]any{"recipes": out})
}

func (h *Handler) createRecipe(w http.ResponseWriter, r *http.Request, userID, _ string) {
	var draft recipe.Draft
	if !decode(w, r, &draft) {
		return
	}
	svc := recipe.NewService(h.d.Recipes, time.Now)
	item, err := svc.Create(r.Context(), userID, draft)
	if err != nil {
		h.failRecipe(w, err, "CreateRecipe")
		return
	}
	respond(w, http.StatusCreated, toRecipePayload(item))
}

func (h *Handler) updateRecipe(w http.ResponseWriter, r *http.Request, userID, id string) {
	var draft recipe.Draft
	if !decode(w, r, &draft) {
		return
	}
	svc := recipe.NewService(h.d.Recipes, time.Now)
	item, err := svc.Update(r.Context(), userID, id, draft)
	if err != nil {
		h.failRecipe(w, err, "UpdateRecipe")
		return
	}
	respond(w, http.StatusOK, toRecipePayload(item))
}

func (h *Handler) deleteRecipe(w http.ResponseWriter, r *http.Request, userID, id string) {
	svc := recipe.NewService(h.d.Recipes, time.Now)
	if err := svc.Delete(r.Context(), userID, id); err != nil {
		h.failRecipe(w, err, "DeleteRecipe")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) failRecipe(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, recipe.ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, recipe.ErrInvalid):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case errors.Is(err, recipe.ErrLimit):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict,
			"đã đạt tối đa "+strconv.Itoa(recipe.MaxPerUser)+" công thức xuất — hãy xoá bớt trước khi thêm")
	default:
		h.d.Log.Error("export: lỗi công thức xuất", "op", op, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

type recipeRunRequest struct {
	RecipeIDs   []string `json:"recipeIds"`
	MinRating   int      `json:"minRating"`
	FlaggedOnly bool     `json:"flaggedOnly"`
}

func (h *Handler) exportImageRecipes(w http.ResponseWriter, r *http.Request, userID, id string) {
	if h.d.Recipes == nil {
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "công thức xuất chưa được bật")
		return
	}
	var req struct {
		RecipeIDs []string `json:"recipeIds"`
	}
	if !decode(w, r, &req) {
		return
	}
	im, err := h.d.Lookup.Image(r.Context(), userID, id)
	if err != nil {
		h.failErr(w, err, "Lookup.Image")
		return
	}
	if !im.exportable() {
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, im.noSourceMessage())
		return
	}
	h.startRecipeRun(w, r, userID, req.RecipeIDs, []Image{im}, 0)
}

func (h *Handler) exportSessionRecipes(w http.ResponseWriter, r *http.Request, userID, id string) {
	if h.d.Recipes == nil {
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "công thức xuất chưa được bật")
		return
	}
	var req recipeRunRequest
	if !decode(w, r, &req) {
		return
	}
	if req.MinRating < 0 || req.MinRating > 5 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "minRating phải từ 0 tới 5")
		return
	}
	all, err := h.d.Lookup.SessionImages(r.Context(), userID, id)
	if err != nil {
		h.failErr(w, err, "Lookup.SessionImages")
		return
	}
	var picked []Image
	skipped := 0
	for _, im := range all {
		if im.Rejected || im.Rating < req.MinRating || (req.FlaggedOnly && !im.Flagged) {
			continue
		}
		if !im.exportable() {
			skipped++
			continue
		}
		picked = append(picked, im)
	}
	h.startRecipeRun(w, r, userID, req.RecipeIDs, picked, skipped)
}

func (h *Handler) startRecipeRun(w http.ResponseWriter, r *http.Request, userID string, recipeIDs []string, picked []Image, skipped int) {
	if len(recipeIDs) == 0 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "cần chọn ít nhất một công thức xuất")
		return
	}
	seen := map[string]bool{}
	unique := make([]string, 0, len(recipeIDs))
	for _, id := range recipeIDs {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) > maxRecipesPerRun {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			fmt.Sprintf("tối đa %d công thức mỗi lượt xuất", maxRecipesPerRun))
		return
	}
	svc := recipe.NewService(h.d.Recipes, time.Now)
	recipes := make([]recipe.Recipe, 0, len(unique))
	for _, id := range unique {
		item, err := svc.Get(r.Context(), userID, id)
		if err != nil {
			h.failRecipe(w, err, "GetRecipe")
			return
		}
		recipes = append(recipes, item)
	}

	if len(picked) > maxRecipeImages {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			fmt.Sprintf("tối đa %d ảnh mỗi lượt xuất theo công thức — hãy lọc theo sao hoặc cờ", maxRecipeImages))
		return
	}
	if len(picked)*len(recipes) > maxRecipeJobs {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			fmt.Sprintf("tối đa %d bản mỗi lượt xuất theo công thức — hãy bớt công thức hoặc ảnh", maxRecipeJobs))
		return
	}
	// Thứ tự xác định dùng chung với đổi tên hàng loạt: {so} ổn định giữa các lần.
	sort.SliceStable(picked, func(i, j int) bool {
		a, b := picked[i], picked[j]
		if !a.CapturedAt.Equal(b.CapturedAt) {
			return a.CapturedAt.Before(b.CapturedAt)
		}
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		return a.ID < b.ID
	})
	if len(picked) == 0 {
		respond(w, http.StatusAccepted, map[string]any{
			"runId": "", "jobIds": []string{}, "count": 0, "skipped": skipped,
		})
		return
	}

	names := make([]string, len(recipes))
	for i, item := range recipes {
		names[i] = item.Name
	}
	folders := recipe.UniqueFolders(names)
	runID := ids.New()
	jobs := make([]Job, 0, len(recipes)*len(picked))
	for ri, item := range recipes {
		for ii, im := range picked {
			name, err := recipe.FileName(item.FilenamePattern, im.SessionName, ii+1, im.Filename, im.CapturedAt)
			if err != nil {
				fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
					fmt.Sprintf("mẫu tên file của công thức %q không dùng được cho ảnh %q: %v",
						item.Name, im.Filename, err))
				return
			}
			p := Payload{
				PresetID: im.PresetID, Overrides: im.Overrides,
				LongEdge: item.LongEdge, Quality: item.Quality,
				Watermark: item.Watermark,
				RunID:     runID, RecipeID: item.ID, Folder: folders[ri], OutputName: name,
			}
			if item.WatermarkLogo != nil {
				p.WatermarkLogoConfig = &LogoConfig{
					Position: item.WatermarkLogo.Position,
					Scale:    item.WatermarkLogo.Scale,
					Opacity:  item.WatermarkLogo.Opacity,
				}
			}
			jobs = append(jobs, Job{UserID: userID, SessionID: im.SessionID, ImageID: im.ID, Payload: p})
		}
	}
	jobIDs, err := h.d.Repo.Enqueue(r.Context(), jobs)
	if err != nil {
		h.failErr(w, err, "Enqueue")
		return
	}
	h.d.Wake()
	respond(w, http.StatusAccepted, map[string]any{
		"runId": runID, "jobIds": jobIDs, "count": len(jobIDs), "skipped": skipped,
	})
}
