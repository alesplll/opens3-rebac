package mocks

//go:generate ../../bin/minimock -i github.com/alesplll/grask/services/metadata/internal/service.BucketService -o . -s "_minimock.go"
//go:generate ../../bin/minimock -i github.com/alesplll/grask/services/metadata/internal/service.ObjectService -o . -s "_minimock.go"
//go:generate ../../bin/minimock -i github.com/alesplll/grask/services/metadata/internal/repository.BucketRepository -o . -s "_minimock.go"
//go:generate ../../bin/minimock -i github.com/alesplll/grask/services/metadata/internal/repository.ObjectRepository -o . -s "_minimock.go"
//go:generate ../../bin/minimock -i github.com/alesplll/grask/shared/pkg/go-kit/client/db.TxManager -o . -s "_minimock.go"
//go:generate ../../bin/minimock -i github.com/alesplll/grask/shared/pkg/go-kit/kafka.Producer -o . -s "_minimock.go"
