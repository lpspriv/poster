package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	//"unicode"

	poster "github.com/alejandropriv/poster/postwriter"
	"github.com/joho/godotenv"
	"github.com/lpspriv/go-auth/oidcauth"
	"github.com/tmc/langchaingo/chains"
)

const maxTopicLength = 500

type createPostRequest struct {
	Topic string `json:"topic"`
}

type createPostResponse struct {
	Topic     string `json:"topic"`
	Post      string `json:"post"`
	ImagePath string `json:"imagePath"`
}

type savedPostSummary struct {
	Filename  string    `json:"filename"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	ImagePath string    `json:"imagePath,omitempty"`
}

type savedPostContent struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

type postGenerator func(context.Context, string) (createPostResponse, error)

func main() {
	if err := loadConfiguration(".env"); err != nil {
		log.Fatal(err)
	}
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8080"
	}
	certFile := strings.TrimSpace(os.Getenv("TLS_CERT_FILE"))
	keyFile := strings.TrimSpace(os.Getenv("TLS_KEY_FILE"))
	if certFile == "" || keyFile == "" {
		log.Fatal("TLS_CERT_FILE and TLS_KEY_FILE are required")
	}
	authContext, cancelAuthContext := context.WithTimeout(context.Background(), 15*time.Second)
	verifier, err := oidcauth.NewVerifier(authContext, os.Getenv("OIDC_ISSUER"), os.Getenv("OIDC_AUDIENCE"))
	cancelAuthContext()
	if err != nil {
		log.Fatal(err)
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           newAPIHandler(generatePost, verifier.Middleware),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
				if err != nil {
					return nil, fmt.Errorf("load HTTPS certificate: %w", err)
				}
				return &certificate, nil
			},
		},
	}
	log.Printf("Poster API HTTPS listening on %s", server.Addr)
	if err := server.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func loadConfiguration(envFile string) error {
	fileValues, err := godotenv.Read(envFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read environment file: %w", err)
	}
	for key, value := range fileValues {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("load %s from environment file: %w", key, err)
			}
		}
	}
	for _, key := range []string{"OPENAI_API_KEY", "SERPAPI_API_KEY"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			return fmt.Errorf("missing required configuration %s", key)
		}
	}
	return nil
}

func newAPIHandler(generate postGenerator, authenticate func(http.Handler) http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /post-image/{filename}", authenticate(generatedImageHandler("POSTS")))
	mux.Handle("GET /api/v1/posts", authenticate(savedPostsHandler("POSTS")))
	mux.Handle("GET /api/v1/posts/{filename}", authenticate(savedPostHandler("POSTS")))
	mux.Handle("GET /healthz", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	mux.Handle("POST /api/v1/posts", authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			writeAPIError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request createPostRequest
		if err := decoder.Decode(&request); err != nil {
			writeDecodeError(w, err)
			return
		}
		if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			writeAPIError(w, http.StatusBadRequest, "request must contain one JSON object")
			return
		}

		topic, err := sanitizeTopic(request.Topic)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}

		result, err := generate(r.Context(), topic)
		if err != nil {
			log.Printf("Failed to generate post: %v", err)
			writeAPIError(w, http.StatusInternalServerError, "post generation failed")
			return
		}
		writeJSON(w, http.StatusCreated, result)
	})))
	return mux
}

func savedPostsHandler(directory string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		entries, err := os.ReadDir(directory)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("Failed to list saved posts: %v", err)
			writeAPIError(w, http.StatusInternalServerError, "could not list saved posts")
			return
		}

		posts := make([]savedPostSummary, 0, len(entries))
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".md" {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				log.Printf("Failed to inspect saved post %q: %v", entry.Name(), err)
				writeAPIError(w, http.StatusInternalServerError, "could not list saved posts")
				return
			}
			if !info.Mode().IsRegular() {
				continue
			}
			imageFilename := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())) + ".png"
			imageInfo, imageErr := os.Lstat(filepath.Join(directory, imageFilename))
			if imageErr != nil && !errors.Is(imageErr, os.ErrNotExist) {
				log.Printf("Failed to inspect image for saved post %q: %v", entry.Name(), imageErr)
				writeAPIError(w, http.StatusInternalServerError, "could not list saved posts")
				return
			}
			imagePath := ""
			if imageErr == nil && imageInfo.Mode().IsRegular() {
				imagePath = "/post-image/" + imageFilename
			}
			posts = append(posts, savedPostSummary{
				Filename:  entry.Name(),
				Title:     postTitleFromFilename(entry.Name()),
				CreatedAt: info.ModTime(),
				ImagePath: imagePath,
			})
		}

		sort.Slice(posts, func(i, j int) bool {
			if posts[i].CreatedAt.Equal(posts[j].CreatedAt) {
				return posts[i].Filename > posts[j].Filename
			}
			return posts[i].CreatedAt.After(posts[j].CreatedAt)
		})
		writeJSON(w, http.StatusOK, posts)
	}
}

func savedPostHandler(directory string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		filename := r.PathValue("filename")
		if filename == "" || filepath.Base(filename) != filename || filepath.Ext(filename) != ".md" {
			http.NotFound(w, r)
			return
		}

		path := filepath.Join(directory, filename)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			log.Printf("Failed to inspect saved post %q: %v", filename, err)
			writeAPIError(w, http.StatusInternalServerError, "could not read saved post")
			return
		}

		content, err := os.ReadFile(path)
		if err != nil {
			log.Printf("Failed to read saved post %q: %v", filename, err)
			writeAPIError(w, http.StatusInternalServerError, "could not read saved post")
			return
		}
		writeJSON(w, http.StatusOK, savedPostContent{Filename: filename, Content: string(content)})
	}
}

func postTitleFromFilename(filename string) string {
	name := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	separator := strings.LastIndex(name, "-")
	if separator >= 0 {
		if _, err := strconv.ParseInt(name[separator+1:], 10, 64); err == nil {
			name = name[:separator]
		}
	}
	return strings.ReplaceAll(name, "-", " ")
}

func generatedImageHandler(directory string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		filename := r.PathValue("filename")
		if filename == "" || filepath.Base(filename) != filename || filepath.Ext(filename) != ".png" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(directory, filename))
	}
}

func generatePost(ctx context.Context, topic string) (createPostResponse, error) {
	researchConfig := researchStepConfig
	if err := researchConfig.SetConfig(map[string]any{"topic": topic}); err != nil {
		return createPostResponse{}, fmt.Errorf("prepare research prompt: %w", err)
	}

	researchAgent, err := poster.NewResearchAgent(ctx, researchConfig)
	if err != nil {
		return createPostResponse{}, fmt.Errorf("create research agent: %w", err)
	}
	research, err := researchAgent.Execute(ctx, researchConfig.Prompt)
	if err != nil {
		return createPostResponse{}, fmt.Errorf("run research agent: %w", err)
	}

	workflow, err := poster.NewSequentialChain(ctx, writeStepConfig, optimizeStepConfig)
	if err != nil {
		return createPostResponse{}, fmt.Errorf("build content chain: %w", err)
	}
	result, err := chains.Call(ctx, workflow, map[string]any{
		writeStepConfig.InputKey: research,
	})
	if err != nil {
		return createPostResponse{}, fmt.Errorf("run content chain: %w", err)
	}
	post, ok := result[optimizeStepConfig.OutputKey].(string)
	if !ok {
		return createPostResponse{}, fmt.Errorf("content chain returned no %q output", optimizeStepConfig.OutputKey)
	}

	filename := fmt.Sprintf("%s-%d", topicFilename(topic, 20), time.Now().UnixNano())
	postPath := filepath.Join("POSTS", filename+".md")
	if err := savePost(postPath, post); err != nil {
		return createPostResponse{}, fmt.Errorf("save post: %w", err)
	}

	imageConfig := imageStepConfig
	imageConfig.ImageOutputPath = filepath.Join("POSTS", filename+".png")
	_, err = poster.GenerateImage(ctx, imageConfig, post)
	if err != nil {
		return createPostResponse{}, fmt.Errorf("generate image: %w", err)
	}
	return createPostResponse{
		Topic:     topic,
		Post:      post,
		ImagePath: "/post-image/" + filename + ".png",
	}, nil
}

func sanitizeTopic(topic string) (string, error) {
	// for _, character := range topic {
	// 	if unicode.IsControl(character) {
	// 		return "", fmt.Errorf("topic must not contain control characters")
	// 	}
	// }
	topic = strings.Join(strings.Fields(topic), " ")
	if topic == "" {
		return "", fmt.Errorf("topic is required")
	}
	if len([]rune(topic)) > maxTopicLength {
		return "", fmt.Errorf("topic must be no more than %d characters", maxTopicLength)
	}
	return topic, nil
}

func writeDecodeError(w http.ResponseWriter, err error) {
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "request body is too large")
		return
	}
	writeAPIError(w, http.StatusBadRequest, "invalid JSON request")
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("Failed to encode API response: %v", err)
	}
}

var filenameSeparator = regexp.MustCompile(`[^a-z0-9]+`)

func topicFilename(topic string, filenameLength int) string {
	slug := filenameSeparator.ReplaceAllString(strings.ToLower(strings.TrimSpace(topic)), "-")
	slug = strings.Trim(slug, "-")

	if len(slug) > filenameLength {
		slug = strings.Trim(slug[:filenameLength], "-")
	}
	if slug == "" {
		return "post"
	}
	return slug
}

func savePost(path, post string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(post+"\n"), 0644)
}
