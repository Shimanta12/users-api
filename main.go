package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

type UserReq struct{
	Name string `json:"name"`
	Email string `json:"email"`
}

type User struct{
	Id int `json:"id"`
	Name string `json:"name"`
	Email string `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

type UserStore struct{
	mu sync.RWMutex
	users map[int]*User
	emails map[string]int
	nextId int
}

func newUserStore() *UserStore{
	return &UserStore{
		users : make(map[int]*User),
		emails : make(map[string]int),
		nextId: 1,
	}
}

func writeJson(w http.ResponseWriter, statusCode int, response any){
	w.Header().Set("Content-Type", "application/json")
	
	w.WriteHeader(statusCode)
	
	err := json.NewEncoder(w).Encode(response)
	if err != nil{
		log.Printf("Failed to encode response: %v", err)
	}
}

func logger(next http.Handler) http.Handler{
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request){
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s took %v\n", r.Method, r.URL, time.Since(start))
	})
}


//dependency injection — sounds fancy, but it just means "pass things(userStore) in instead of grabbing globals.
func createUserHandler(userStore *UserStore) http.HandlerFunc{
	return func(w http.ResponseWriter, r *http.Request){
		var userReq UserReq
		
		err := json.NewDecoder(r.Body).Decode(&userReq)
		if err != nil{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "bad request : invalid json",
			})
			return
		}
		
		if userReq.Name == ""{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "name is required",
			})
			return
		}
		
		if userReq.Email == ""{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "email is required",
			})
			return
		}
		
		_, formatErr := mail.ParseAddress(userReq.Email)
		if formatErr != nil{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "invalid email format",
			})
			return
		}
		
		userStore.mu.Lock()
		defer userStore.mu.Unlock()
		
		_, ok := userStore.emails[userReq.Email]
		if ok{
			writeJson(w, http.StatusConflict, map[string]string{
				"error" : "user already exists",
			})
			return
		}
		
		newUser := User{
			Id: userStore.nextId,
			Name: userReq.Name,
			Email: userReq.Email,
			CreatedAt: time.Now(),
		}
		
		userStore.users[userStore.nextId] = &newUser
		userStore.emails[newUser.Email] = userStore.nextId
		userStore.nextId++
		
		writeJson(w, http.StatusCreated, newUser)
	}
}

func getUsersHandler(userStore *UserStore) http.HandlerFunc{

	return func(w http.ResponseWriter, r *http.Request){
		userStore.mu.RLock()
		defer userStore.mu.RUnlock()
		
		users := make([]*User, 0, len(userStore.users))
		for _, user := range userStore.users{
			users = append(users, user)
		}
		writeJson(w, http.StatusOK, users)
	}
}

func getUserHandler(userStore *UserStore)http.HandlerFunc{
	return func(w http.ResponseWriter, r *http.Request){
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "id must be a valid number",
			})
			return
		}
		
		userStore.mu.RLock()
		defer userStore.mu.RUnlock()
		
		user, ok := userStore.users[id];
		if !ok{
			writeJson(w, http.StatusNotFound, map[string]string{
				"error" : "user not found",
			})
			return
		}
		writeJson(w, http.StatusOK, user)
	}
}

func deleteUserHandler(userStore *UserStore) http.HandlerFunc{
	return func(w http.ResponseWriter, r *http.Request){
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "id must be a valid number",
			})
			return
		}
		
		userStore.mu.Lock()
		defer userStore.mu.Unlock()
		
		user, ok := userStore.users[id]
		if !ok{
			writeJson(w, http.StatusNotFound, map[string]string{
				"error" : "user not found",
			})
			return
		}
		
		delete(userStore.emails, user.Email)
		delete(userStore.users, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

func modifyUserHandler(userStore *UserStore) http.HandlerFunc{
	return func(w http.ResponseWriter, r *http.Request){
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "id must be a valid number",
			})
			return
		}
		
		userStore.mu.Lock()
		defer userStore.mu.Unlock()
		
		user, ok := userStore.users[id]
		if !ok{
			writeJson(w, http.StatusNotFound, map[string]string{
				"error" : "user not found",
			})
			return
		}
		
		var userReq UserReq
		
		jsonErr := json.NewDecoder(r.Body).Decode(&userReq)
		if jsonErr != nil{
			writeJson(w, http.StatusBadRequest, map[string]string{
				"error" : "bad request: invalid json",
			})
			return
		}
		
		if userReq.Email != ""{
			_, formatErr := mail.ParseAddress(userReq.Email)
			if formatErr != nil{
				writeJson(w, http.StatusBadRequest, map[string]string{
					"error" : "invalid email format",
				})
				return
			}
			
			existingId, ok := userStore.emails[userReq.Email]
			if ok && existingId != id{
				writeJson(w, http.StatusConflict, map[string]string{
					"error" : "email already exists",
				})
				return
			}
			delete(userStore.emails, user.Email)
			user.Email = userReq.Email
			userStore.emails[user.Email] = id
		}
		if userReq.Name != ""{
			user.Name = userReq.Name
		}
		
		writeJson(w, http.StatusOK, user)
	}
}

func main(){
	userStore  := newUserStore()

	// Router
	mux := http.NewServeMux()
	
	// Routes
	mux.HandleFunc("POST /users", createUserHandler(userStore))
	mux.HandleFunc("GET /users", getUsersHandler(userStore))
	mux.HandleFunc("GET /users/{id}", getUserHandler(userStore))
	mux.HandleFunc("DELETE /users/{id}", deleteUserHandler(userStore))
	mux.HandleFunc("PATCH /users/{id}", modifyUserHandler(userStore))
	
	server := http.Server{
		Addr: "localhost:8080",
		Handler: logger(mux),
		ReadTimeout: 5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout: 120 * time.Second,
	}

	go func(){
		fmt.Println("Server running on http://localhost:8080")
		err := server.ListenAndServe()
		if err != nil && err != http.ErrServerClosed{
			log.Fatalf("Server error: %v", err)
		}
	}()
	
	// Graceful shutdown
	quit := make(chan os.Signal, 1)

	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	<-quit
	fmt.Println()
	log.Println("shutdown signal recieved, shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 10 * time.Second)
	defer cancel()

	err := server.Shutdown(ctx)
	if err != nil{
		log.Fatalf("Shutdown failed: %v", err)
	}

	log.Println("server stopped cleanly")
}