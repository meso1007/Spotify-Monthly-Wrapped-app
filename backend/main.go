package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
	"github.com/zmb3/spotify/v2"
	spotifyauth "github.com/zmb3/spotify/v2/auth"
	"golang.org/x/oauth2" // 追加が必要
)

const state = "random-string-verification"

var (
	auth *spotifyauth.Authenticator
	ch   = make(chan *spotify.Client)
	conn *pgx.Conn
)

func main() {
	godotenv.Load()

	// 1. DB接続
	ctx := context.Background()
	var err error
	conn, err = pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("❌ DB接続失敗: %v", err)
	}
	defer conn.Close(ctx)

	// 2. Spotify認証設定
	auth = spotifyauth.New(
		spotifyauth.WithRedirectURL(os.Getenv("SPOTIFY_REDIRECT_URI")),
		spotifyauth.WithScopes(spotifyauth.ScopeUserReadRecentlyPlayed),
		spotifyauth.WithClientID(os.Getenv("SPOTIFY_ID")),
		spotifyauth.WithClientSecret(os.Getenv("SPOTIFY_SECRET")),
	)

	var client *spotify.Client

	// --- 3. 認証モードの分岐 ---
	refreshToken := os.Getenv("SPOTIFY_REFRESH_TOKEN")

	if refreshToken != "" {
		// 【自動実行モード】
		fmt.Println("🔄 RefreshTokenを使用して自動認証中...")
		t := &oauth2.Token{
			RefreshToken: refreshToken,
			Expiry:       time.Now().Add(-time.Hour), // 期限切れを装い強制更新
		}
		client = spotify.New(auth.Client(ctx, t))
	} else {
		// 【手動ログインモード】
		http.HandleFunc("/callback", completeAuth)
		go func() {
			fmt.Println("📢 ブラウザ認証待ち (8080ポート)...")
			http.ListenAndServe(":8080", nil)
		}()

		url := auth.AuthURL(state)
		fmt.Printf("\n--- 以下のURLでログインしてRefreshTokenを取得してください ---\n%s\n\n", url)
		client = <-ch
	}

	// 4. データ取得と保存（どちらのモードでも実行される）
	recentlyPlayed, err := client.PlayerRecentlyPlayed(ctx)
	if err != nil {
		log.Fatalf("❌ 履歴取得失敗: %v", err)
	}

	saveToDB(recentlyPlayed)
}

func saveToDB(items []spotify.RecentlyPlayedItem) {
	fmt.Println("\n--- DB保存開始 ---")
	query := `
		INSERT INTO play_history (spotify_id, track_name, artist_name, played_at, image_url)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (spotify_id, played_at) DO NOTHING
	`
	count := 0
	ctx := context.Background()
	for _, item := range items {
		imageURL := ""
		if len(item.Track.Album.Images) > 0 {
			imageURL = item.Track.Album.Images[0].URL
		}
		_, err := conn.Exec(ctx, query, item.Track.ID, item.Track.Name, item.Track.Artists[0].Name, item.PlayedAt, imageURL)
		if err == nil {
			count++
		}
	}
	fmt.Printf("✅ %d 曲を処理完了！\n", count)
}

func completeAuth(w http.ResponseWriter, r *http.Request) {
	tok, err := auth.Token(r.Context(), state, r)
	if err != nil {
		http.Error(w, "Error", 500)
		return
	}
	client := spotify.New(auth.Client(r.Context(), tok))
	fmt.Fprintf(w, "Login Completed! Check terminal.")
	ch <- client
}
