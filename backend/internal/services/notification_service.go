package services

type NotificationService interface {
}

type notificationService struct {
}

func NewNotificationService() NotificationService {
	return &notificationService{}
}
