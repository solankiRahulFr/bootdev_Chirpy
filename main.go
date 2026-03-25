package main

import (
	"Chirpy/internal/auth"
	"Chirpy/internal/database"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/joho/godotenv"

	_ "github.com/lib/pq"
)

type Server struct {
}

type apiConfig struct {
	fileserverHits atomic.Int32
	db             *database.Queries
	env            string
	tokenSecret    string
	polkaAPIKey    string
}

func main() {
	godotenv.Load()
	dbURL := os.Getenv("DB_URL")
	env := os.Getenv("PLATFORM")
	polkaAPIKey := os.Getenv("POLKA_API_KEY")
	tokenSecret := os.Getenv("SECRET_KEY")

	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %s", err)
	}
	defer db.Close()
	dbQueries := database.New(db)
	apiCfg := &apiConfig{
		db:          dbQueries,
		env:         env,
		tokenSecret: tokenSecret,
		polkaAPIKey: polkaAPIKey,
	}
	mux := http.NewServeMux()

	server := &http.Server{
		Addr:    ":8080",
		Handler: mux,
	}
	// readiness endpoint
	mux.HandleFunc("GET /api/healthz", readinessHandler)

	// mux.Handle("/", http.FileServer(http.Dir("./static/")))
	// mux.Handle("/assets/", http.StripPrefix("/assets/", http.FileServer(http.Dir("./assets/"))))
	// static files under /app/
	fileServer := http.FileServer(http.Dir("."))
	mux.Handle("/app/",
		apiCfg.middlewareMetricsInc(
			http.StripPrefix("/app", fileServer)))

	// Metrics endpoint
	mux.HandleFunc("GET /admin/metrics", apiCfg.metricsHandler)

	// Reset endpoint
	mux.HandleFunc("POST /admin/reset", apiCfg.resetHandler)

	// Validate chirpy messages endpoint
	mux.HandleFunc("POST /api/validate_chirp", apiCfg.validateChirpHandler)

	// add a user
	mux.HandleFunc("POST /api/users", apiCfg.addUserHandler)

	// add a chirp message
	mux.HandleFunc("POST /api/chirps", apiCfg.addChirpHandler)

	// get all chirp messages
	mux.HandleFunc("GET /api/chirps", apiCfg.getChirpsHandler)

	// get all chirp from a chirp id
	mux.HandleFunc("GET /api/chirps/{chirpID}", apiCfg.getChirpsfromIDHandler)

	// loging in for usres endpoint
	mux.HandleFunc("POST /api/login", apiCfg.loginHandler)

	// refresh token endpoint
	mux.HandleFunc("POST /api/refresh", apiCfg.refreshHandler)

	// revoke token endpoint
	mux.HandleFunc("POST /api/revoke", apiCfg.revokeHandler)

	// end point so that user can update thier own email and password
	mux.HandleFunc("PUT /api/users", apiCfg.updateUserHandler)

	// end point to delete the chirp message using chirp id
	mux.HandleFunc("DELETE /api/chirps/{chirpID}", apiCfg.deleteChirpHandler)

	mux.HandleFunc("POST /api/polka/webhooks", apiCfg.UpdateChirpRedHandler)

	server.ListenAndServe()
	log.Println("Serving on :8080")
	log.Fatal(server.ListenAndServe())
}

func readinessHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
}

func (cfg *apiConfig) middlewareMetricsInc(next http.Handler) http.Handler {
	// if platform env is not dev return 403 forbidden error
	if cfg.env != "dev" {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte("Forbidden"))
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg.fileserverHits.Add(1)
		next.ServeHTTP(w, r)
	})
}

// Metrics handler - shows current hit count
func (cfg *apiConfig) metricsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	hits := cfg.fileserverHits.Load()
	w.Write([]byte(fmt.Sprintf(`<!DOCTYPE html>
<html>
  <body>
	<h1>Welcome, Chirpy Admin</h1>
	<p>Chirpy has been visited %d times!</p>
  </body>
</html>`, hits)))
}

// Reset handler - resets counter to 0
func (cfg *apiConfig) resetHandler(w http.ResponseWriter, r *http.Request) {
	// deleteing all users from database
	err := cfg.db.DeleteUsers(r.Context())
	if err != nil {
		log.Printf("Error deleting users: %s", err)
		http.Error(w, "Failed to reset users", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	cfg.fileserverHits.Store(0)
	w.Write([]byte("Users reset and hit count reset to 0"))
}

// Validate chirp handler - validates incoming chirp messages
func (cfg *apiConfig) validateChirpHandler(w http.ResponseWriter, r *http.Request) {
	type chirp struct {
		Body string `json:"body"`
	}
	type chirpError struct {
		Error string `json:"error"`
	}
	type chirpResponse struct {
		CleanedBody string `json:"cleaned_body"`
	}
	decoder := json.NewDecoder(r.Body)
	c := chirp{}
	err := decoder.Decode(&c)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	if len(c.Body) > 140 {
		errMsg := chirpError{Error: "Chirp body must be between 1 and 140 characters"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write(dat)
	} else {
		words := strings.Split(c.Body, " ")
		for i, word := range words {
			if strings.ToLower(word) == "kerfuffle" || strings.ToLower(word) == "sharbert" || strings.ToLower(word) == "fornax" {
				words[i] = "****"
			}
		}
		resp := chirpResponse{CleanedBody: strings.Join(words, " ")}
		dat, err := json.Marshal(resp)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		w.Write(dat)
	}

}

// Add user handler - adds a new user to the database
func (cfg *apiConfig) addUserHandler(w http.ResponseWriter, r *http.Request) {
	type user struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	type userError struct {
		Error string `json:"error"`
	}
	type userResponse struct {
		ID          string    `json:"id"`
		Email       string    `json:"email"`
		IsChirpyRed bool      `json:"is_chirpy_red"`
		CreatedAt   time.Time `json:"created_at"`
		UpdatedAt   time.Time `json:"updated_at"`
	}
	decoder := json.NewDecoder(r.Body)
	u := user{}
	err := decoder.Decode(&u)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if u.Email == "" {
		errMsg := userError{Error: "Email is required"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write(dat)
		return
	}
	if u.Password == "" {
		errMsg := userError{Error: "Password is required"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write(dat)
		return
	}
	hashedPassword, err := auth.HashPassword(u.Password)
	if err != nil {
		log.Printf("Error hashing password: %s", err)
		http.Error(w, "Failed to hash password", http.StatusInternalServerError)
		return
	}

	userBody := database.CreateUserParams{
		Email:          u.Email,
		HashedPassword: hashedPassword,
	}
	createdUser, err := cfg.db.CreateUser(r.Context(), userBody)
	if err != nil {
		log.Printf("Error creating user: %s", err)
		http.Error(w, "Failed to create user", http.StatusInternalServerError)
		return
	}
	resp := userResponse{
		ID:          createdUser.ID.String(),
		Email:       createdUser.Email,
		IsChirpyRed: createdUser.IsChirpyRed,
		CreatedAt:   createdUser.CreatedAt.Time,
		UpdatedAt:   createdUser.UpdatedAt.Time,
	}
	dat, err := json.Marshal(resp)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	w.Write(dat)
}

// Add chirp handler - adds a new chirp message to the database
func (cfg *apiConfig) addChirpHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "Missing Authorization header", http.StatusUnauthorized)
		return
	}
	tokenString, err := auth.GetBearerToken(r.Header)
	if err != nil {
		http.Error(w, "Invalid Authorization header", http.StatusUnauthorized)
		return
	}
	userid, err := auth.ValidateJWT(tokenString, cfg.tokenSecret)
	if err != nil {
		http.Error(w, "Invalid token", http.StatusUnauthorized)
		return
	}

	type chirp struct {
		Body string `json:"body"`
	}

	type chirpError struct {
		Error string `json:"error"`
	}
	type chirpResponse struct {
		ID        string    `json:"id"`
		UserID    string    `json:"user_id"`
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	decoder := json.NewDecoder(r.Body)
	c := chirp{}
	err = decoder.Decode(&c)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if c.Body == "" {
		errMsg := chirpError{Error: "Body is required"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write(dat)
		return
	}
	if len(c.Body) > 140 {
		errMsg := chirpError{Error: "Chirp body must be between 1 and 140 characters"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write(dat)
		return
	}
	chirpBody := database.CreateChirpParams{
		UserID: userid,
		Body:   c.Body,
	}
	createdChirp, err := cfg.db.CreateChirp(r.Context(), chirpBody)
	if err != nil {
		log.Printf("Error creating chirp: %s", err)
		http.Error(w, "Failed to create chirp", http.StatusInternalServerError)
		return
	}
	resp := chirpResponse{
		ID:        createdChirp.ID.String(),
		UserID:    createdChirp.UserID.String(),
		Body:      createdChirp.Body,
		CreatedAt: createdChirp.CreatedAt.Time,
		UpdatedAt: createdChirp.UpdatedAt.Time,
	}
	dat, err := json.Marshal(resp)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	w.Write(dat)
}

// Get chirps handler - gets all chirp messages for a user from the database
func (cfg *apiConfig) getChirpsHandler(w http.ResponseWriter, r *http.Request) {

	authorID := r.URL.Query().Get("author_id")
	sortParam := r.URL.Query().Get("sort")

	type chirpResponse struct {
		ID        string    `json:"id"`
		UserID    string    `json:"user_id"`
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}

	chirps, err := cfg.db.GetChirps(r.Context())
	if err != nil {
		log.Printf("Error getting chirps: %s", err)
		http.Error(w, "Failed to get chirps", http.StatusInternalServerError)
		return
	}
	var resp []chirpResponse

	if authorID == "" {
		for _, c := range chirps {
			resp = append(resp, chirpResponse{
				ID:        c.ID.String(),
				UserID:    c.UserID.String(),
				Body:      c.Body,
				CreatedAt: c.CreatedAt.Time,
				UpdatedAt: c.UpdatedAt.Time,
			})
		}
	} else {
		for _, c := range chirps {
			if c.UserID.String() == authorID {
				resp = append(resp, chirpResponse{
					ID:        c.ID.String(),
					UserID:    c.UserID.String(),
					Body:      c.Body,
					CreatedAt: c.CreatedAt.Time,
					UpdatedAt: c.UpdatedAt.Time,
				})
			}
		}
	}
	if sortParam == "asc" || sortParam == "" {
		sort.Slice(resp, func(i, j int) bool { return resp[i].CreatedAt.Before(resp[j].CreatedAt) })
	} else {
		sort.Slice(resp, func(i, j int) bool { return resp[i].CreatedAt.After(resp[j].CreatedAt) })
	}
	dat, err := json.Marshal(resp)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(dat)
}

// Get chirps by user id handler - gets all chirp messages for a user from the database using http.request.PathValue
func (cfg *apiConfig) getChirpsfromIDHandler(w http.ResponseWriter, r *http.Request) {
	type chirpResponse struct {
		ID        string    `json:"id"`
		UserID    string    `json:"user_id"`
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}

	chirpId := r.PathValue("chirpID")
	chirpUUID, err := uuid.Parse(chirpId)
	if err != nil {
		log.Printf("Error parsing chirp ID: %s", err)
		http.Error(w, "Invalid chirp ID", http.StatusBadRequest)
		return
	}

	chirps, err := cfg.db.GetChirpByID(r.Context(), chirpUUID)
	if err != nil {
		http.Error(w, "Chirp not found", http.StatusNotFound)
		return
	}

	cres := chirpResponse{
		ID:        chirps.ID.String(),
		UserID:    chirps.UserID.String(),
		Body:      chirps.Body,
		CreatedAt: chirps.CreatedAt.Time,
		UpdatedAt: chirps.UpdatedAt.Time,
	}

	dat, err := json.Marshal(cres)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(dat)
}

// Login handler - logs in a user and checks password
// Access tokens (JWTs) should expire after 1 hour. Expiration time is stored in the exp claim. You can remove the optional expires_in_seconds parameter from the endpoint.
func (cfg *apiConfig) loginHandler(w http.ResponseWriter, r *http.Request) {
	type loginRequest struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	type loginResponse struct {
		ID           string    `json:"id"`
		UserID       string    `json:"user_id"`
		Email        string    `json:"email"`
		IsChirpyRed  bool      `json:"is_chirpy_red"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
		Token        string    `json:"token"`
		RefreshToken string    `json:"refresh_token"`
	}
	type loginError struct {
		Error string `json:"error"`
	}
	decoder := json.NewDecoder(r.Body)
	req := loginRequest{}
	err := decoder.Decode(&req)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if req.Email == "" || req.Password == "" {
		errMsg := loginError{Error: "Email and Password are required"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write(dat)
		return
	}
	user, err := cfg.db.GetUserByEmail(r.Context(), req.Email)
	if err != nil {
		http.Error(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}
	match, err := auth.CheckPasswordHash(req.Password, user.HashedPassword)
	if err != nil || !match {
		http.Error(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}
	token, err := auth.MakeJWT(user.ID, cfg.tokenSecret, time.Hour)
	if err != nil {
		http.Error(w, "Failed to create token", http.StatusInternalServerError)
		return
	}
	refreshToken := auth.MakeRefreshToken()
	expiresAt := time.Now().Add(60 * 24 * time.Hour)
	err = cfg.db.CreateRefreshToken(r.Context(), database.CreateRefreshTokenParams{
		Token:     refreshToken,
		UserID:    user.ID,
		ExpiresAt: expiresAt,
		RevokedAt: sql.NullTime{Valid: false},
	})
	if err != nil {
		log.Printf("Error creating refresh token: %s", err)
		http.Error(w, "Failed to create refresh token", http.StatusInternalServerError)
		return
	}

	resp := loginResponse{
		ID:           user.ID.String(),
		UserID:       user.ID.String(),
		Email:        user.Email,
		IsChirpyRed:  user.IsChirpyRed,
		CreatedAt:    user.CreatedAt.Time,
		UpdatedAt:    user.UpdatedAt.Time,
		Token:        token,
		RefreshToken: refreshToken,
	}
	dat, err := json.Marshal(resp)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(dat)
}

// Refresh handler - refreshes access token using refresh token
func (cfg *apiConfig) refreshHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "Missing Authorization header", http.StatusUnauthorized)
		return
	}
	refreshToken, err := auth.GetBearerToken(r.Header)
	if err != nil {
		http.Error(w, "Invalid Authorization header", http.StatusUnauthorized)
		return
	}
	rt, err := cfg.db.GetRefreshToken(r.Context(), refreshToken)
	if err != nil {
		http.Error(w, "Invalid refresh token", http.StatusUnauthorized)
		return
	}
	if time.Now().After(rt.ExpiresAt) {
		http.Error(w, "Refresh token expired", http.StatusUnauthorized)
		return
	}
	if rt.RevokedAt.Valid {
		http.Error(w, "Refresh token revoked", http.StatusUnauthorized)
		return
	}
	token, err := auth.MakeJWT(rt.UserID, cfg.tokenSecret, time.Hour)
	if err != nil {
		http.Error(w, "Failed to create token", http.StatusInternalServerError)
		return
	}
	resp := map[string]string{"token": token}
	dat, err := json.Marshal(resp)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(dat)
}

// Revoke handler - revokes refresh token
func (cfg *apiConfig) revokeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "Missing Authorization header", http.StatusUnauthorized)
		return
	}
	refreshToken, err := auth.GetBearerToken(r.Header)
	if err != nil {
		http.Error(w, "Invalid Authorization header", http.StatusUnauthorized)
		return
	}
	now := time.Now()
	err = cfg.db.RevokeRefreshToken(r.Context(), database.RevokeRefreshTokenParams{
		Token:     refreshToken,
		RevokedAt: sql.NullTime{Time: now, Valid: true},
		UpdatedAt: sql.NullTime{Time: now, Valid: true},
	})
	if err != nil {
		log.Printf("Error revoking token: %s", err)
		http.Error(w, "Failed to revoke token", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(204)
}

func (cfg *apiConfig) updateUserHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "Missing Authorization header", http.StatusUnauthorized)
		return
	}
	tokenString, err := auth.GetBearerToken(r.Header)
	if err != nil {
		http.Error(w, "Invalid Authorization header", http.StatusUnauthorized)
		return
	}
	userid, err := auth.ValidateJWT(tokenString, cfg.tokenSecret)
	if err != nil {
		http.Error(w, "Invalid token", http.StatusUnauthorized)
		return
	}

	type updateUserRequest struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	type updateUserResponse struct {
		ID          string    `json:"id"`
		Email       string    `json:"email"`
		IsChirpyRed bool      `json:"is_chirpy_red"`
		CreatedAt   time.Time `json:"created_at"`
		UpdatedAt   time.Time `json:"updated_at"`
	}
	type updateUserError struct {
		Error string `json:"error"`
	}
	decoder := json.NewDecoder(r.Body)
	req := updateUserRequest{}
	err = decoder.Decode(&req)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if req.Email == "" && req.Password == "" {
		errMsg := updateUserError{Error: "Email or Password is required"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		w.Write(dat)
		return
	}
	var hashedPassword string
	if req.Password != "" {
		hashedPassword, err = auth.HashPassword(req.Password)
		if err != nil {
			log.Printf("Error hashing password: %s", err)
			http.Error(w, "Failed to hash password", http.StatusInternalServerError)
			return
		}
	}
	updateParams := database.UpdateUserParams{
		ID:             userid,
		Email:          req.Email,
		HashedPassword: hashedPassword,
	}
	updatedUser, err := cfg.db.UpdateUser(r.Context(), updateParams)
	if err != nil {
		log.Printf("Error updating user: %s", err)
		http.Error(w, "Failed to update user", http.StatusInternalServerError)
		return
	}
	resp := updateUserResponse{
		ID:          updatedUser.ID.String(),
		Email:       updatedUser.Email,
		IsChirpyRed: updatedUser.IsChirpyRed,
		CreatedAt:   updatedUser.CreatedAt.Time,
		UpdatedAt:   updatedUser.UpdatedAt.Time,
	}
	dat, err := json.Marshal(resp)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(dat)
}

// handler to delete a chirp message using chirp id
func (cfg *apiConfig) deleteChirpHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "Missing Authorization header", http.StatusUnauthorized)
		return
	}
	tokenString, err := auth.GetBearerToken(r.Header)
	if err != nil {
		http.Error(w, "Invalid Authorization header", http.StatusForbidden)
		return
	}
	userid, err := auth.ValidateJWT(tokenString, cfg.tokenSecret)
	if err != nil {
		http.Error(w, "Invalid token", http.StatusForbidden)
		return
	}

	// check if the chirp belongs to the user
	chirpUser, err := cfg.db.GetChirpByID(r.Context(), uuid.MustParse(r.PathValue("chirpID")))

	if err != nil {
		log.Printf("Error getting chirp: %s", err)
		http.Error(w, "Chirp not found", http.StatusNotFound)
		return
	}
	if chirpUser.UserID != userid {
		http.Error(w, "Forbidden: You can only delete your own chirps", http.StatusForbidden)
		return
	}

	chirpId := r.PathValue("chirpID")
	chirpUUID, err := uuid.Parse(chirpId)
	if err != nil {
		log.Printf("Error parsing chirp ID: %s", err)
		http.Error(w, "Invalid chirp ID", http.StatusBadRequest)
		return
	}

	err = cfg.db.DeleteChirpsByChirpID(r.Context(), chirpUUID)
	if err != nil {
		log.Printf("Error deleting chirp: %s", err)
		http.Error(w, "Failed to delete chirp", http.StatusNotFound)
		return
	}
	w.WriteHeader(204)
}

func (cfg *apiConfig) UpdateChirpRedHandler(w http.ResponseWriter, r *http.Request) {

	apiKey, err := auth.GetAPIKey(r.Header)
	if err != nil {
		http.Error(w, "Invalid API key", http.StatusUnauthorized)
		return
	}
	if apiKey != cfg.polkaAPIKey {
		http.Error(w, "Invalid API key", http.StatusUnauthorized)
		return
	}

	type webhookRequest struct {
		Event string `json:"event"`
		Data  struct {
			UserID string `json:"user_id"`
		} `json:"data"`
	}
	type webhookResponse struct {
		ID          string    `json:"id"`
		Email       string    `json:"email"`
		IsChirpyRed bool      `json:"is_chirpy_red"`
		CreatedAt   time.Time `json:"created_at"`
		UpdatedAt   time.Time `json:"updated_at"`
	}
	type webhookError struct {
		Error string `json:"error"`
	}
	decoder := json.NewDecoder(r.Body)
	req := webhookRequest{}
	err = decoder.Decode(&req)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if req.Event != "user.upgraded" {
		errMsg := webhookError{Error: "Invalid event type"}
		dat, err := json.Marshal(errMsg)
		if err != nil {
			log.Printf("Error marshalling JSON: %s", err)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(204)
		w.Write(dat)
		return
	}
	userID, err := uuid.Parse(req.Data.UserID)
	if err != nil {
		log.Printf("Error parsing user ID: %s", err)
		http.Error(w, "Invalid user ID", http.StatusBadRequest)
		return
	}
	updateParams := database.UpdateUserIsChirpyRedParams{
		ID:          userID,
		IsChirpyRed: true,
	}
	updatedUser, err := cfg.db.UpdateUserIsChirpyRed(r.Context(), updateParams)
	if err != nil {
		log.Printf("Error updating user: %s", err)
		http.Error(w, "Failed to update user", http.StatusNotFound)
		return
	}
	resp := webhookResponse{
		ID:          updatedUser.ID.String(),
		Email:       updatedUser.Email,
		IsChirpyRed: updatedUser.IsChirpyRed,
		CreatedAt:   updatedUser.CreatedAt.Time,
		UpdatedAt:   updatedUser.UpdatedAt.Time,
	}
	dat, err := json.Marshal(resp)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(204)
	w.Write(dat)
}
