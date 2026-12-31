package config

import (
	"encoding/json"
	"log"
	"os"
)

type Config struct {
	ClientID          string  `json:"client_id"`
	AccessToken       string  `json:"access_token"`
	RefreshToken      string  `json:"refresh_token"`
	TargetChannel     string  `json:"target_channel"`
	RedeemName        string  `json:"redeem_name"`
	ImageFile         string  `json:"image_file"`
	Port              int     `json:"port"`
	OverlayWidth      int     `json:"overlay_width"`
	OverlayHeight     int     `json:"overlay_height"`
	PreviewScale      float64 `json:"preview_scale"`
	PreviewCount      int     `json:"preview_count"`
	SizeVariationMin  float64 `json:"size_variation_min"`
	SizeVariationMax  float64 `json:"size_variation_max"`
	ClusteringEnabled bool    `json:"clustering_enabled"`
}

const File = "data/config.json"

func Load() Config {
	os.MkdirAll("data", 0644)
	cfg := Config{ClusteringEnabled: true}
	data, err := os.ReadFile(File)
	if err != nil {
		saveErr := Save(cfg)
		_ = saveErr
		return cfg
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("Failed to parse config.json: %v", err)
	}
	return cfg
}

func Save(cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(File, data, 0644)
}
