package config

import (
	"log"
	"os"
	"time"

	"feldrise.com/balade/database"
	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/clock"
	"feldrise.com/balade/pkg/giftvouchers"
	"feldrise.com/balade/pkg/notifications/email"
	"feldrise.com/balade/pkg/payments"
	"feldrise.com/balade/pkg/payments/receipt"
	"feldrise.com/balade/pkg/payments/stripe"
	"feldrise.com/balade/pkg/ratelimit"
	"feldrise.com/balade/pkg/security"
	"github.com/spf13/viper"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func doesEnvExists(name string) bool {
	_, exists := os.LookupEnv(name)
	return exists
}

type Constants struct {
	// Constants
	Port           string `yaml:"port"`
	JWTSecret      string `yaml:"jwtSecret"`
	DataPath       string `yaml:"dataPath"`
	BaseURL        string `yaml:"baseURL"`
	ApplicationURL string `yaml:"applicationURL"`

	// OpenAI
	OpenAI struct {
		APIKey string `yaml:"apiKey"`
	} `yaml:"openai"`

	// Email
	EmailCredentials struct {
		Host     string `yaml:"host"`
		Port     int    `yaml:"port"`
		Email    string `yaml:"email"`
		Password string `yaml:"password"`
	} `yaml:"emailCredentials"`

	// Database
	ConnectionString string `yaml:"connectionString"`
}

type Config struct {
	Constants

	// Repositories
	RambleRepository                 dbmodel.RambleRepository
	ReservationRepository            dbmodel.ReservationRepository
	GuideRepository                  dbmodel.GuideRepository
	UserPermissionOverrideRepository dbmodel.UserPermissionOverrideRepository
	UserRepository                   dbmodel.UserRepository
	RoleRepository                   dbmodel.RoleRepository
	PaymentRepository                dbmodel.PaymentRepository
	GiftVoucherRepository            dbmodel.GiftVoucherRepository

	// Services
	EmailService       email.EmailService
	PaymentService     payments.PaymentService
	GiftVoucherService *giftvouchers.Service
	Clock              clock.Clock

	// GiftVoucherAttempts counts the unknown codes of gift vouchers tried by
	// each client, to refuse a client trying too many.
	GiftVoucherAttempts *ratelimit.AttemptLimiter

	// GiftVoucherPurchases counts the purchases of gift vouchers started by
	// each client, each a Stripe payment, to refuse a client starting too many.
	GiftVoucherPurchases *ratelimit.AttemptLimiter
}

// A client trying giftVoucherAttemptsLimit unknown codes of gift vouchers
// within giftVoucherAttemptsWindow is refused until the oldest is older.
const (
	giftVoucherAttemptsLimit  = 10
	giftVoucherAttemptsWindow = time.Hour
)

// A client starting giftVoucherPurchasesLimit purchases of gift vouchers
// within giftVoucherPurchasesWindow is refused until the oldest is older. A
// buyer offering several vouchers, or trying a declined card again, stays far
// below; a script stops at 240 Stripe payments a day per address.
const (
	giftVoucherPurchasesLimit  = 10
	giftVoucherPurchasesWindow = time.Hour
)

// Services are the external dependencies of the API, replaced by fakes in tests.
type Services struct {
	EmailService  email.EmailService
	StripeService stripe.StripeService
	Clock         clock.Clock
	// PaymentTimeouts are shortened by tests, zero in production.
	PaymentTimeouts dbmodel.PaymentTimeouts
}

func initViper(configName string) (Constants, error) {
	viper.AddConfigPath(".")
	viper.SetConfigType("yaml")
	viper.SetConfigName(configName)

	err := viper.ReadInConfig()
	if _, ok := err.(viper.ConfigFileNotFoundError); !ok && err != nil {
		return Constants{}, err
	}

	// At this point, the only error would be a missing config file
	if err != nil {
		err = initViperEnv()

		if err != nil {
			return Constants{}, err
		}
	}

	var constants Constants
	err = viper.Unmarshal(&constants)

	return constants, err
}

func initViperEnv() error {
	if !doesEnvExists("PORT") ||
		!doesEnvExists("JWT_SECRET") ||
		!doesEnvExists("DATA_PATH") ||
		!doesEnvExists("BASE_URL") ||
		!doesEnvExists("APPLICATION_URL") ||
		!doesEnvExists("EMAIL_HOST") ||
		!doesEnvExists("EMAIL_PORT") ||
		!doesEnvExists("EMAIL_EMAIL") ||
		!doesEnvExists("EMAIL_PASSWORD") ||
		!doesEnvExists("CONNECTION_STRING") {
		return &MissingEnvVariableError{}
	}

	viper.SetDefault("port", os.Getenv("PORT"))
	viper.SetDefault("jwtSecret", os.Getenv("JWT_SECRET"))
	viper.SetDefault("dataPath", os.Getenv("DATA_PATH"))
	viper.SetDefault("baseURL", os.Getenv("BASE_URL"))
	viper.SetDefault("applicationURL", os.Getenv("APPLICATION_URL"))
	viper.SetDefault("emailCredentials.host", os.Getenv("EMAIL_HOST"))
	viper.SetDefault("emailCredentials.port", os.Getenv("EMAIL_PORT"))
	viper.SetDefault("emailCredentials.email", os.Getenv("EMAIL_EMAIL"))
	viper.SetDefault("emailCredentials.password", os.Getenv("EMAIL_PASSWORD"))
	viper.SetDefault("connectionString", os.Getenv("CONNECTION_STRING"))

	return nil
}

func New() (*Config, error) {
	constants, err := initViper("config")
	if err != nil {
		return nil, err
	}

	// Database
	databaseSession, err := gorm.Open(postgres.Open(constants.ConnectionString), &gorm.Config{})
	if err != nil {
		return nil, err
	}

	database.Migrate(databaseSession)

	if err := database.ShrinkStoredImages(databaseSession, constants.DataPath); err != nil {
		log.Printf("Error shrinking the stored images: %s", err)
	}

	services := Services{
		EmailService: email.NewEmailService(
			constants.DataPath+"/emails",
			email.Credentials{
				Host:     constants.EmailCredentials.Host,
				Port:     constants.EmailCredentials.Port,
				Email:    constants.EmailCredentials.Email,
				Password: constants.EmailCredentials.Password,
			},
		),
		StripeService: stripe.NewStripeService(),
		Clock:         clock.Real(),
	}

	return Build(constants, databaseSession, services), nil
}

// Build wires the repositories and services on an already migrated database.
func Build(constants Constants, databaseSession *gorm.DB, services Services) *Config {
	config := Config{Constants: constants}

	config.RambleRepository = dbmodel.NewRambleRepository(databaseSession)
	config.ReservationRepository = dbmodel.NewReservationRepository(databaseSession)
	config.GuideRepository = dbmodel.NewGuideRepository(databaseSession)
	config.UserPermissionOverrideRepository = dbmodel.NewUserPermissionOverrideRepository(databaseSession)
	config.UserRepository = dbmodel.NewUserRepository(databaseSession)
	config.RoleRepository = dbmodel.NewRoleRepository(databaseSession)
	config.PaymentRepository = dbmodel.NewPaymentRepository(databaseSession, services.PaymentTimeouts)
	config.GiftVoucherRepository = dbmodel.NewGiftVoucherRepository(databaseSession)

	config.EmailService = services.EmailService
	config.Clock = services.Clock
	config.GiftVoucherAttempts = ratelimit.NewAttemptLimiter(services.Clock, giftVoucherAttemptsLimit, giftVoucherAttemptsWindow)
	config.GiftVoucherPurchases = ratelimit.NewAttemptLimiter(services.Clock, giftVoucherPurchasesLimit, giftVoucherPurchasesWindow)

	// Payment Service
	encryptionService := security.NewEncryptionService(constants.JWTSecret)
	config.GiftVoucherService = giftvouchers.NewService(
		config.GiftVoucherRepository,
		config.GuideRepository,
		services.StripeService,
		encryptionService,
		services.EmailService,
		services.Clock,
		constants.ApplicationURL,
	)
	config.PaymentService = payments.NewPaymentService(
		config.PaymentRepository,
		config.RambleRepository,
		config.GuideRepository,
		services.StripeService,
		encryptionService,
		services.Clock,
		config.GiftVoucherService,
		receipt.NewNotifier(config.ReservationRepository, services.EmailService, constants.ApplicationURL),
	)

	return &config
}
