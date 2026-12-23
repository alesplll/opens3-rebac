package mocks

//go:generate go run github.com/gojuno/minimock/v3/cmd/minimock@v3.4.7 -g -i github.com/alesplll/grask/services/gateway/internal/client.MetadataClient -o . -s _minimock.go
//go:generate go run github.com/gojuno/minimock/v3/cmd/minimock@v3.4.7 -g -i github.com/alesplll/grask/services/gateway/internal/client.StorageClient -o . -s _minimock.go
//go:generate go run github.com/gojuno/minimock/v3/cmd/minimock@v3.4.7 -g -i github.com/alesplll/grask/services/gateway/internal/service.ObjectService -o . -s _minimock.go
