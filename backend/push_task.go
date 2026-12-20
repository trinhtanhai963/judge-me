package main

import (
	"context"
	"encoding/json"
	"log"

	amqp "github.com/rabbitmq/amqp091-go"
)

type SubmissionTask struct {
	SubmissionID int    `json:"submission_id"`
	ProblemCode  string `json:"problem_code"`
	LanguageKey  string `json:"language_key"`
	Source       string `json:"source"`
}

func main() {
	conn, err := amqp.Dial("amqp://guest:guest@localhost:5672/")
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()

	ch, err := conn.Channel()
	if err != nil {
		log.Fatal(err)
	}
	defer ch.Close()

	task := SubmissionTask{
		SubmissionID: 1,
		ProblemCode:  "DSU",
		LanguageKey:  "CPP14",
		Source:       "#include <iostream>\nusing namespace std;\nint main() { cout << 1; return 0; }",
	}

	body, _ := json.Marshal(task)

	err = ch.PublishWithContext(context.Background(),
		"",            // exchange
		"submission_tasks", // routing key
		false,         // mandatory
		false,         // immediate
		amqp.Publishing{
			ContentType: "application/json",
			Body:        body,
		})
	if err != nil {
		log.Fatal(err)
	}
	log.Println("Pushed successfully")
}
