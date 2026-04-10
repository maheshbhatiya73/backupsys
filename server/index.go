package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"backup-system/storage"
	"backup-system/utils"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

type Server struct {
	httpServer *http.Server
	db         *storage.DB
}

func New(debug bool, db *storage.DB) *Server {
	if debug {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()
	router.Use(gin.Recovery())

	// Protected routes
	api := router.Group("/api")
	api.Use(APIKeyAuth())
	{
		api.GET("/health", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"status":  "ok",
				"service": "backupsys",
				"time":    time.Now().Format(time.RFC3339),
			})
		})

		api.GET("/system_info", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			item, err := db.GetSystemInfo(ctx)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					c.JSON(http.StatusNotFound, gin.H{
						"success": false,
						"error":   "system_info not found",
					})
					return
				}

				log.Error().Err(err).Msg("failed to fetch system_info")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to fetch system_info",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data":    item,
			})
		})

		api.GET("/app_config", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			item, err := db.GetAppConfig(ctx)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					c.JSON(http.StatusNotFound, gin.H{
						"success": false,
						"error":   "app_config not found",
					})
					return
				}

				log.Error().Err(err).Msg("failed to fetch app_config")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to fetch app_config",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data":    item,
			})
		})

		api.POST("/app_config", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			var payload storage.AppConfigRecord

			if err := c.ShouldBindJSON(&payload); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid request body",
				})
				return
			}

			id, err := db.CreateAppConfig(ctx, &payload)
			if err != nil {
				log.Error().Err(err).Msg("failed to create app_config")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to create app_config",
				})
				return
			}

			log.Info().Str("table", "app_config").Int64("id", id).Msg("table synced successfully")

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"id":      id,
			})
		})

		api.PUT("/app_config", func(c *gin.Context) {

			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			var payload storage.AppConfigRecord

			if err := c.ShouldBindJSON(&payload); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid request body",
				})
				return
			}

			err := db.UpdateAppConfig(ctx, &payload)
			if err != nil {
				log.Error().Err(err).Msg("failed to update app_config")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to update app_config",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
			})
		})

		api.DELETE("/app_config", func(c *gin.Context) {

			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			err := db.DeleteAppConfig(ctx)
			if err != nil {

				log.Error().Err(err).Msg("failed to delete app_config")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to delete app_config",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
			})
		})

		api.GET("/backup_progress", func(c *gin.Context) {
			items, err := db.GetAllBackupProgress()
			if err != nil {
				log.Error().Err(err).Msg("failed to fetch backup_progress")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to fetch backup_progress",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"count":   len(items),
				"data":    items,
			})
		})

		api.GET("/backup_progress/:run_id", func(c *gin.Context) {
			runID := c.Param("run_id")
			if runID == "" {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "run_id is required",
				})
				return
			}

			item, err := db.GetBackupProgress(runID)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					c.JSON(http.StatusNotFound, gin.H{
						"success": false,
						"error":   "backup_progress not found",
					})
					return
				}

				log.Error().Err(err).Str("run_id", runID).Msg("failed to fetch backup_progress by run_id")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to fetch backup_progress",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data":    item,
			})
		})

		api.GET("/backup_progress/job/:job_id", func(c *gin.Context) {
			jobIDStr := c.Param("job_id")
			jobID, err := strconv.Atoi(jobIDStr)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid job_id",
				})
				return
			}

			items, err := db.GetBackupProgressByJobID(jobID)
			if err != nil {
				log.Error().Err(err).Int("job_id", jobID).Msg("failed to fetch backup_progress by job_id")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to fetch backup_progress",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"count":   len(items),
				"data":    items,
			})
		})

		// DELETE /api/backup_progress - Delete all backup progress records
		api.DELETE("/backup_progress", func(c *gin.Context) {
			err := db.DeleteAllBackupProgress()
			if err != nil {
				log.Error().Err(err).Msg("failed to delete all backup_progress")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to delete all backup_progress",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"message": "all backup progress records deleted",
			})
		})

		// DELETE /api/backup_progress/:run_id - Delete backup progress by run_id
		api.DELETE("/backup_progress/:run_id", func(c *gin.Context) {
			runID := c.Param("run_id")
			if runID == "" {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "run_id is required",
				})
				return
			}

			err := db.DeleteBackupProgressByRunID(runID)
			if err != nil {
				log.Error().Err(err).Str("run_id", runID).Msg("failed to delete backup_progress by run_id")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to delete backup_progress: " + err.Error(),
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"message": "backup progress record deleted successfully",
			})
		})

		// DELETE /api/backup_progress/job/:job_id - Delete all backup progress by job_id
		api.DELETE("/backup_progress/job/:job_id", func(c *gin.Context) {
			jobIDStr := c.Param("job_id")
			jobID, err := strconv.Atoi(jobIDStr)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid job_id",
				})
				return
			}

			err = db.DeleteBackupProgressByJobID(jobID)
			if err != nil {
				log.Error().Err(err).Int("job_id", jobID).Msg("failed to delete backup_progress by job_id")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to delete backup_progress: " + err.Error(),
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"message": "backup progress records deleted successfully",
			})
		})

		api.GET("/backup_target", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			item, err := db.GetBackupTarget(ctx)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					c.JSON(http.StatusNotFound, gin.H{
						"success": false,
						"error":   "backup_target not found",
					})
					return
				}

				log.Error().Err(err).Msg("failed to fetch backup_target")
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to fetch backup_target",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data":    item,
			})
		})

		api.POST("/backup_target", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			var payload storage.BackupTarget

			if err := c.ShouldBindJSON(&payload); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid request body",
				})
				return
			}

			id, err := db.CreateBackupTarget(ctx, &payload)
			if err != nil {
				log.Error().Err(err).Msg("failed to create backup_target")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to create backup_target",
				})
				return
			}

			log.Info().Str("table", "backup_target").Int64("id", id).Msg("table synced successfully")

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"id":      id,
			})
		})

		api.PUT("/backup_target", func(c *gin.Context) {

			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			var payload storage.BackupTarget

			if err := c.ShouldBindJSON(&payload); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid request body",
				})
				return
			}

			err := db.UpdateBackupTarget(ctx, &payload)
			if err != nil {
				log.Error().Err(err).Msg("failed to update backup_target")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to update backup_target",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
			})
		})

		api.DELETE("/backup_target", func(c *gin.Context) {

			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			err := db.DeleteBackupTarget(ctx)
			if err != nil {

				log.Error().Err(err).Msg("failed to delete backup_target")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to delete backup_target",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
			})
		})

		api.GET("/backup_settings", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			item, err := db.GetBackupSettings(ctx)
			if err != nil {

				if errors.Is(err, sql.ErrNoRows) {
					c.JSON(http.StatusNotFound, gin.H{
						"success": false,
						"error":   "backup_settings not found",
					})
					return
				}

				log.Error().Err(err).Msg("failed to fetch backup_settings")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to fetch backup_settings",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data":    item,
			})
		})

		api.PUT("/backup_settings", func(c *gin.Context) {

			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			var payload storage.BackupSettings

			if err := c.ShouldBindJSON(&payload); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid request body",
				})
				return
			}

			err := db.UpdateBackupSettings(ctx, &payload)
			if err != nil {
				log.Error().Err(err).Msg("failed to update backup_settings")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to update backup_settings",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
			})
		})

		api.POST("/backup_settings", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			var payload storage.BackupSettings

			if err := c.ShouldBindJSON(&payload); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid request body",
				})
				return
			}

			id, err := db.CreateBackupSettings(ctx, &payload)
			if err != nil {
				log.Error().Err(err).Msg("failed to create backup_settings")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to create backup_settings",
				})
				return
			}

			log.Info().Str("table", "backup_settings").Int64("id", id).Msg("table synced successfully")

			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"id":      id,
			})
		})

		api.DELETE("/backup_settings", func(c *gin.Context) {

			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			err := db.DeleteBackupSettings(ctx)
			if err != nil {
				log.Error().Err(err).Msg("failed to delete backup_settings")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to delete backup_settings",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success": true,
			})
		})

		api.POST("/path_check", func(c *gin.Context) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			var req storage.PathCheckRequest
			if err := c.ShouldBindJSON(&req); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid request body",
				})
				return
			}

			result, err := db.CheckPaths(ctx, req.Path)
			if err != nil {
				log.Error().Err(err).Msg("Failed to check path")

				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"error":   "failed to check path",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"success":   true,
				"os":        result.OS,
				"path":      result.Path,
				"available": result.Available,
			})
		})
	}

	host := "0.0.0.0"
	port := utils.GetAgentPort()

	srv := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", host, port),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	return &Server{
		httpServer: srv,
		db:         db,
	}
}

func (s *Server) Start() {
	go func() {
		log.Info().Str("addr", s.httpServer.Addr).Msg("API server started")
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error().Err(err).Msg("API server failed")
		}
	}()
}

func (s *Server) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.httpServer.Shutdown(ctx)
}
