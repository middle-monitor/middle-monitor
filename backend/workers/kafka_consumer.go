package workers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/segmentio/kafka-go"
	"middle-monitor/backend/models"
	"middle-monitor/backend/services"
)

// AgentMetricsPayload is used to wrap the payload with orgID for agent metrics
type AgentMetricsPayload struct {
	Metrics models.AgentMetrics `json:"metrics"`
	OrgID   int64               `json:"org_id"`
}

var (
	otlpReceiver *services.OTLPReceiverService
)

func StartKafkaConsumers(db *sql.DB, opensearch *services.OpenSearchService) {
	brokers := os.Getenv("KAFKA_BROKERS")
	if brokers == "" {
		slog.Warn("kafka brokers not set, skipping consumers")
		return
	}

	if opensearch != nil {
		otlpReceiver = services.NewOTLPReceiverService(opensearch, db)
	}

	errorService := services.NewErrorService(db)
	agentService := services.NewAgentService(db)

	slog.Info("starting kafka consumers", "brokers", brokers)
	ensureTopics(brokers, []string{
		services.TopicTraces, services.TopicLogs, services.TopicMetrics, services.TopicSDKErrors,
		services.TopicAgentMetrics, services.TopicCheckResults,
	})

	go consumeTopic(brokers, services.TopicTraces, "worker-group", func(msg kafka.Message) {
		if otlpReceiver != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := otlpReceiver.ReceiveTraces(ctx, msg.Value, services.OrgIDFromHeaders(msg.Headers)); err != nil {
				slog.Error("failed to process traces", "error", err)
			}
		}
	})

	go consumeTopic(brokers, services.TopicLogs, "worker-group", func(msg kafka.Message) {
		if otlpReceiver != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := otlpReceiver.ReceiveLogs(ctx, msg.Value, services.OrgIDFromHeaders(msg.Headers)); err != nil {
				slog.Error("failed to process logs", "error", err)
			}
		}
	})

	go consumeTopic(brokers, services.TopicMetrics, "worker-group", func(msg kafka.Message) {
		if otlpReceiver != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := otlpReceiver.ReceiveMetrics(ctx, msg.Value, services.OrgIDFromHeaders(msg.Headers)); err != nil {
				slog.Error("failed to process metrics", "error", err)
			}
		}
	})

	go consumeTopic(brokers, services.TopicSDKErrors, "worker-group", func(msg kafka.Message) {
		var appErr models.ApplicationError
		if err := json.Unmarshal(msg.Value, &appErr); err == nil {
			result, err := errorService.CreateError(appErr)
			if err != nil {
				slog.Error("failed to save sdk error", "error", err)
				return
			}
			if opensearch != nil {
				if err := opensearch.IndexError(context.Background(), services.ErrorDoc(result)); err != nil {
					slog.Error("failed to index error to opensearch", "error", err)
				}
			}
		} else {
			slog.Error("failed to parse sdk error payload", "error", err)
		}
	})

	go consumeTopic(brokers, services.TopicAgentMetrics, "worker-group", func(msg kafka.Message) {
		var payload AgentMetricsPayload
		if err := json.Unmarshal(msg.Value, &payload); err == nil {
			if err := agentService.StoreMetrics(payload.Metrics, payload.OrgID); err != nil {
				slog.Error("failed to store agent metrics", "error", err)
			}
		} else {
			slog.Error("failed to parse agent metrics payload", "error", err)
		}
	})

	go consumeTopic(brokers, services.TopicCheckResults, "worker-group", func(msg kafka.Message) {
		var batch models.CommandResultBatch
		if err := json.Unmarshal(msg.Value, &batch); err != nil {
			slog.Error("failed to parse command results payload", "error", err)
			return
		}
		if err := processCommandResults(db, opensearch, batch); err != nil {
			slog.Error("failed to process command results", "zone", batch.Zone, "count", len(batch.Results), "error", err)
		}
	})
}

// ensureTopics creates the consumed topics before their readers join the group.
// They are otherwise created by the first message a receiver produces, and on
// a fresh install that came after the readers joined: every reader of the
// shared group then kept an empty assignment until the worker restarted,
// partition watch notwithstanding.
func ensureTopics(brokers string, topics []string) {
	client := &kafka.Client{Addr: kafka.TCP(brokers), Timeout: 10 * time.Second}
	req := &kafka.CreateTopicsRequest{}
	for _, topic := range topics {
		// -1 keeps the broker's defaults, as auto-creation does.
		req.Topics = append(req.Topics, kafka.TopicConfig{Topic: topic, NumPartitions: -1, ReplicationFactor: -1})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := client.CreateTopics(ctx, req)
	if err != nil {
		slog.Warn("kafka topics not created, a consumer may wait for its topic until restart", "error", err)
		return
	}
	for topic, topicErr := range res.Errors {
		if topicErr != nil && !errors.Is(topicErr, kafka.TopicAlreadyExists) {
			slog.Warn("kafka topic not created", "topic", topic, "error", topicErr)
		}
	}
}

// consumeTopic reads messages from the topic
func consumeTopic(brokers, topic, groupID string, handler func(kafka.Message)) {
	r := kafka.NewReader(kafka.ReaderConfig{
		Brokers:  []string{brokers},
		GroupID:  groupID,
		Topic:    topic,
		MinBytes: 10e3, // 10KB
		MaxBytes: 10e6, // 10MB
		// Topics are created by the first message produced, often after this
		// reader joined: without the watch it keeps an empty assignment forever.
		WatchPartitionChanges: true,
	})

	slog.Info("kafka consumer listening", "topic", topic)

	consumeLoop(context.Background(), r, topic, handler)

	if err := r.Close(); err != nil {
		slog.Error("kafka consumer close failed", "topic", topic, "error", err)
	}
}

type messageReader interface {
	FetchMessage(ctx context.Context) (kafka.Message, error)
	CommitMessages(ctx context.Context, msgs ...kafka.Message) error
}

var fetchRetryDelay = 5 * time.Second

// consumeLoop only returns when ctx ends. The reader rejoins the group by itself
// after a broker hiccup; leaving on the first fetch error stopped ingestion for
// days on 2026-11-22 while the worker kept running.
func consumeLoop(ctx context.Context, r messageReader, topic string, handler func(kafka.Message)) {
	for {
		m, err := r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("kafka fetch failed, retrying", "topic", topic, "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(fetchRetryDelay):
			}
			continue
		}

		handler(m)

		if err := r.CommitMessages(ctx, m); err != nil {
			slog.Error("kafka consumer commit failed", "topic", topic, "error", err)
		}
	}
}
